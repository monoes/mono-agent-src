package org

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/orgenv"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/orgdesign"
)

// chatOrgDocumentWrites are the org commands, among those a chat without run
// execution may call, that write an org's document. Each names the org in its
// first argument, except reconcile, which writes every org of the folder.
var chatOrgDocumentWrites = []string{
	"create-json", "rename", "reconcile", "automation add", "automation remove", "automation-role remove", "grant remove",
}

// ChatOrgDocumentWrites lists them, each below `org`.
func ChatOrgDocumentWrites() []string { return slices.Clone(chatOrgDocumentWrites) }

// guardChatOrgWrites holds those commands to orgenv.ChatOrgWriteRefusal in
// such a chat.
func guardChatOrgWrites(group *cobra.Command, env *orgEnv) {
	for _, path := range chatOrgDocumentWrites {
		c, _, err := group.Find(strings.Fields(path))
		if err != nil || c == group || c.RunE == nil {
			continue // TestEveryOrgDocumentWriteOfAChatExists holds the list to the tree
		}
		run := c.RunE
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if operator.ChatWithoutRuns() {
				if err := env.refuseChatOrgWrite(cmd, path, args); err != nil {
					return err
				}
			}
			return run(cmd, args)
		}
	}
}

func (env *orgEnv) refuseChatOrgWrite(cmd *cobra.Command, path string, args []string) error {
	// The folder the document is written to decides which monomind runs it.
	var root string
	if _, _, profileRoot, err := env.Profile(); err == nil {
		root = profileRoot
	} else if root, err = env.RootErr(); err != nil {
		return err
	}
	var names []string
	if len(args) > 0 {
		names = args[:1]
	} else {
		docs, _, err := orgdesign.LoadAll(root)
		if err != nil {
			return err
		}
		for _, d := range docs {
			names = append(names, d.Name)
		}
	}
	for _, name := range append([]string{""}, names...) {
		if why := orgenv.ChatOrgWriteRefusal(cmd.Context(), root, name); why != "" {
			return env.d.InvalidInput("org %s is refused: this chat was started without run execution, and %s. Ask the user to "+
				"restart the chat with runs enabled, or to do it themselves", path, why)
		}
	}
	return nil
}

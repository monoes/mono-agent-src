// Package task is `monoagentcli task`: the profile's task board for people and AI agents (the
// store is internal/tasks'). Everything the commands need from the CLI around them comes in
// through Deps, so they can be tested in isolation. `task os` (os.go) is the macOS Services
// menu.
package task

import (
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/storage"
)

// Deps is what the commands take from the CLI around them.
type Deps struct {
	// JSONOutput reports the global --json flag; it is read when a command runs.
	JSONOutput func() bool
	// ProfileID is the profile --profile names (an id or a name), else the active one once
	// OpenDB has resolved it; it is read when a command runs.
	ProfileID func() string
	// OpenDB opens (and migrates) the database the command is pointed at.
	OpenDB func() (*storage.Database, error)
	// NotFound builds the CLI's not-found error (exit code 2).
	NotFound func(format string, a ...interface{}) error
	// InvalidInput builds the CLI's invalid-input error (exit code 3).
	InvalidInput func(format string, a ...interface{}) error
	// WriteJSON writes the --json document.
	WriteJSON func(w io.Writer, v any) error
	// WithJSONErrors makes a command print its error as the CLI's --json error document.
	WithJSONErrors func(cmd *cobra.Command)
	// Getenv reads the environment that says who the caller is: MONOAGENT_ACTOR and the
	// agent-context markers of internal/orgsign.
	Getenv func(key string) string
	// NotOperator says why this process is not the operator's own terminal
	// though no agent named itself (internal/operator.Refusal: a chat's run,
	// a process a workflow node started, any kind of agent), or "". Only what
	// the operator alone may do reads it: whom the history names is Getenv's.
	NotOperator func() string
	// AddedBy names that caller, for the author of a task it adds
	// (internal/operator.Caller: chat, workflow:<execution id>, agent:<kind>),
	// or "" for the operator.
	AddedBy func() string
	// StdinIsTerminal says whether `task agents allow` runs at a terminal, where it may ask.
	StdinIsTerminal func() bool
	// DBPath is --db-path as given: `task os` writes it, made absolute, into a menu.
	DBPath func() string
	// OpenDBUnresolved opens (and migrates) the database without resolving --profile:
	// `task os status` and `uninstall` take their profiles from the menus, and some may
	// be deleted.
	OpenDBUnresolved func() (*storage.Database, error)
	// SendStartingHost runs queue (it queues a send for the coder host) the way `coder sessions send` does: a stale host is
	// stopped first, and a host is started once the send is queued (chat.SendStartingHost). Nil runs queue alone.
	SendStartingHost func(queue func() (queued bool, err error)) (hostStarted bool, err error)
}

// splitCSV splits a comma-separated list, dropping blank items (the CLI's splitCSV).
func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

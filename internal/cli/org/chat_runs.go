package org

import (
	"context"

	"github.com/monoes/mono-agent/internal/cli/orgenv"
	"github.com/monoes/mono-agent/internal/operator"
)

// refuseUnsignedOrgWrite refuses a chat without run execution `org create-json`
// where monomind runs unsigned orgs: there a live daemon takes a document's
// schedule and prechecks up by itself, new or replaced. Where monomind enforces
// signatures the document waits for the user's.
func (env *orgEnv) refuseUnsignedOrgWrite(ctx context.Context) error {
	if !operator.ChatWithoutRuns() {
		return nil
	}
	// The folder the document is written to decides which monomind runs it.
	var root string
	if _, _, profileRoot, err := env.Profile(); err == nil {
		root = profileRoot
	} else {
		root = env.root()
	}
	if orgenv.SigningOn(ctx, root) {
		return nil
	}
	return env.d.InvalidInput("org create-json is refused: this chat was started without run execution, and this monomind (older than 2.21) " +
		"would run the document without the user's signature. Use the create_org tool without a schedule, or ask the user to restart " +
		"the chat with runs enabled")
}

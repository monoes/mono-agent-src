package org

import (
	"bytes"
	"context"

	"github.com/monoes/mono-agent/internal/cli/orgenv"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/orgdesign"
)

// refuseArmingSchedule refuses a chat without run execution an org document
// with a schedule where monomind runs unsigned orgs: a live daemon would start
// it by itself. Where monomind enforces signatures it waits for the user's.
func (env *orgEnv) refuseArmingSchedule(ctx context.Context, d *orgdesign.Doc) error {
	switch string(bytes.TrimSpace(d.Schedule)) {
	case "", "null", `""`:
		return nil
	}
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
	return env.d.InvalidInput("a scheduled org is refused: this chat was started without run execution, and this monomind would run the schedule " +
		"without the user's signature. Create it without a schedule, or ask the user to restart the chat with runs enabled")
}

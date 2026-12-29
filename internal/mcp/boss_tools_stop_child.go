package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/monoes/mono-agent/internal/coderhost"
)

// session_boss_stop_child: the boss cleanly stops a descendant child task session (and any sub-sessions below it),
// stops their linked coder sessions, and cancels/closes open person items belonging to those stopped child sessions
// so abandoned or superseded child teams cannot permanently block session_boss_finish_begin.
func bossStopChildTool() tool {
	return tool{
		name: "session_boss_stop_child", mutating: true,
		annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": false}, handler: toolSessionBossStopChild,
		description: bossIntro + "Cleanly stops a descendant child task session (and any sub-sessions below it), stops their coder sessions, " +
			"and closes open person items belonging to those stopped child sessions so they do not block session_boss_finish_begin. " +
			"Never stops your own session or a session outside your tree. Returns {session, state, conversation, stoppedSessions, closedPersonItems}.",
		schema: objSchema(map[string]interface{}{
			"session": intParam("The task session id of the descendant child session to stop"),
			"reason":  strParam("Optional reason why the child session is being stopped"),
		}, "session"),
	}
}

func toolSessionBossStopChild(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Session int64  `json:"session"`
		Reason  string `json:"reason"`
	}
	if err := decodeTaskArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Session <= 0 {
		return nil, sessionToolErr(fmt.Errorf("%w: session is required", coderhost.ErrInvalid))
	}
	st, sc, profile, err := s.bossScope(ctx)
	if err != nil {
		return nil, err
	}
	res, err := st.BossStopChild(ctx, sc, profile, a.Session, a.Reason)
	if err != nil {
		return nil, sessionToolErr(err)
	}
	return res, nil
}

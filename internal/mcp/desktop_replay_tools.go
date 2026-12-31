package mcp

import (
	"context"
	"encoding/json"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/replay"
)

// desktopReplayTools save and run replays. They are here, beside the CLI,
// because a run belongs to the session that did it.
func desktopReplayTools() []tool {
	return []tool{
		{name: "desktop_replay_save", global: true, mutating: true, annotations: map[string]bool{"readOnlyHint": false},
			description: "Save the desktop actions you performed and verified as a replay script. It refuses uncertain or ambiguous runs and stores no secrets.",
			schema: objSchema(map[string]interface{}{
				"name":      strParam("Replay name"),
				"last":      map[string]interface{}{"type": "integer", "description": "Save only the last n actions"},
				"keep_text": map[string]interface{}{"type": "boolean", "description": "Store typed text that does not look sensitive"},
			}, "name"),
			handler: desktopReplaySave},
		{name: "desktop_replay_run", global: true, mutating: true, annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": true},
			description: "Run a saved replay. It stops at anything missing, ambiguous or uncertain; sends, deletes and purchases wait for the user's yes again. " + desktopWhen,
			schema: objSchema(map[string]interface{}{
				"name":   strParam("Replay name"),
				"inputs": map[string]interface{}{"type": "object", "additionalProperties": map[string]interface{}{"type": "string"}},
			}, "name"),
			handler: desktopReplayRun},
	}
}

func replayFile(name string) (string, error) {
	home, err := desktopctl.Home()
	if err != nil {
		return "", err
	}
	return replay.Path(desktopctl.PathsUnder(home).Replays, name)
}

func desktopReplaySave(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Name     string `json:"name"`
		Last     int    `json:"last"`
		KeepText bool   `json:"keep_text"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	path, err := replayFile(a.Name)
	if err != nil {
		return nil, err
	}
	c, err := s.desktopClient()
	if err != nil {
		return nil, err
	}
	res, err := c.Call(ctx, desktopctl.Request{Op: desktopctl.OpHistory})
	if err != nil {
		return nil, err
	}
	script, err := replay.FromRun(a.Name, res.History, replay.Options{Last: a.Last, KeepText: a.KeepText})
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": path, "replay": script}, replay.Save(path, script)
}

func desktopReplayRun(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Name   string            `json:"name"`
		Inputs map[string]string `json:"inputs"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	path, err := replayFile(a.Name)
	if err != nil {
		return nil, err
	}
	script, err := replay.Load(path)
	if err != nil {
		return nil, err
	}
	c, err := s.desktopClient()
	if err != nil {
		return nil, err
	}
	return replay.Run(ctx, c, script, a.Inputs), nil
}

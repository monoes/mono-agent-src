package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDesktopSightParameters(t *testing.T) {
	props := map[string]string{}
	for _, tl := range desktopTools() {
		b, err := json.Marshal(tl.schema)
		if err != nil {
			t.Fatal(err)
		}
		props[tl.name] = string(b)
	}
	for tool, names := range map[string][]string{"desktop_see": {`"ocr"`}, "desktop_act": {`"point"`, `"path"`, "draw"}} {
		for _, n := range names {
			if !strings.Contains(props[tool], n) {
				t.Errorf("%s lacks %s", tool, n)
			}
		}
	}
	s, drv := desktopServer(t)
	_, err := callTool(context.Background(), s, "desktop_act", json.RawMessage(`{"action":"draw","observation":"o","path":["1,1 2,2"]}`))
	if err == nil || !strings.Contains(err.Error(), "observation") || len(drv.Acted) != 0 {
		t.Fatal(err)
	}
}

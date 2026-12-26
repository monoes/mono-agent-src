package monomind

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// blockedModelsMonomind lists one claude model and reports filtered as what it
// dropped.
func blockedModelsMonomind(t *testing.T, filtered string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "monomind")
	script := "#!/bin/sh\n" +
		`if [ "$1" = "--version" ]; then echo '{"v":1,"version":"9.0.0","min_caller":"1.0.0","capabilities":["agent-exec","agent-scan","org-json-v1","agent-models"]}'; exit 0; fi` + "\n" +
		`echo '{"v":1,"runtime":"claude","supported":true,"models":[{"id":"opus","resolved_id":"claude-opus-5-5","label":"Opus"}],"filtered":` + filtered + `}'` + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvOverride, bin)
	ResetCapabilityCache()
	t.Cleanup(ResetCapabilityCache)
}

// The built-in models stand in for ones the live list lacks, but not for ones
// monomind says it blocks: today it names the alias, later the full id.
func TestListModelsDoesNotAddBackABlockedModel(t *testing.T) {
	for name, filtered := range map[string]string{
		"alias":       `[{"id":"fable","label":"Fable","reason":"blocked"}]`,
		"full id":     `[{"id":"claude-fable-5-1","label":"Fable 5.1","reason":"blocked"}]`,
		"resolved id": `[{"id":"fable","resolved_id":"claude-fable-5-1","reason":"blocked"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			blockedModelsMonomind(t, filtered)
			got, err := ListModels(context.Background(), "claude", "")
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			for _, m := range got {
				seen[m.ID] = true
			}
			if seen["claude-fable-5-1"] {
				t.Errorf("the blocked model is offered: %+v", got)
			}
			if !seen["claude-sonnet-5-5"] || !seen["claude-haiku-5-5"] || !seen["opus"] {
				t.Errorf("the other built-in and live models must stay: %+v", got)
			}
		})
	}
}

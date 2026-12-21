package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolAccessTextMatchesUI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "wails-app", "frontend", "src", "locales", "en.json"))
	if err != nil {
		t.Fatal(err)
	}
	var en struct {
		SettingsPage map[string]any `json:"settingsPage"`
		UI6          map[string]any `json:"ui6SetPage"`
	}
	if err := json.Unmarshal(raw, &en); err != nil {
		t.Fatal(err)
	}
	if got := en.SettingsPage["assistantToolAccess"]; got != AssistantToolsSettingLabel {
		t.Fatalf("section label in the UI is %q, the assistant is told %q", got, AssistantToolsSettingLabel)
	}
	if got := en.UI6["tools_enable"]; got != AssistantToolsOptionLabel {
		t.Fatalf("option label in the UI is %q, the assistant is told %q", got, AssistantToolsOptionLabel)
	}
	src, err := os.ReadFile("chat_run.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), `"Assistant tool access"`) {
		t.Fatal("chat_run.go names the setting with a label the UI does not show")
	}
	if !strings.Contains(string(src), "AssistantToolsSettingPath") || !strings.Contains(string(src), "AssistantToolsScopeNote") {
		t.Fatal("the empty-tools message must use the shared path and scope note")
	}
}

func TestToolAccessAssistantCannotChangeIt(t *testing.T) {
	// The model's message says it cannot, and no Go chat tool writes the
	// localStorage-held setting (it has no backend store to write).
	if !strings.Contains(AssistantToolsScopeNote, "you cannot") {
		t.Fatal("scope note must say the assistant cannot change the setting")
	}
}

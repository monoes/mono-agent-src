package desktopctl

import "testing"

func TestClassify(t *testing.T) {
	app := App{Name: "Notes"}
	button := func(name string, path ...string) Target {
		return Target{Node: &Node{Role: "button", Name: name}, Path: path}
	}
	field := Target{Node: &Node{Role: "textfield", Name: "Body"}}
	for _, c := range []struct {
		name string
		a    Action
		t    Target
		want Level
	}{
		{"plain button", Action{Kind: ActClick}, button("New Note"), LevelDraft},
		{"delete", Action{Kind: ActClick}, button("Delete"), LevelConseq},
		{"nameless", Action{Kind: ActClick}, button(""), LevelConseq},
		{"in a dialog", Action{Kind: ActClick}, button("Proceed", "window", "sheet"), LevelConseq},
		{"cancel in a dialog", Action{Kind: ActClick}, button("Cancel", "window", "sheet"), LevelDraft},
		{"typing", Action{Kind: ActType, Text: "hi"}, field, LevelDraft},
		{"typing a return", Action{Kind: ActType, Text: "hi\n"}, field, LevelConseq},
		{"password by name", Action{Kind: ActClick}, button("Password"), LevelRefused},
		{"captcha", Action{Kind: ActClick}, button("I'm not a robot"), LevelRefused},
		{"tab", Action{Kind: ActPress, Key: "Tab"}, Target{}, LevelDraft},
		{"return", Action{Kind: ActPress, Key: "return"}, Target{}, LevelConseq},
	} {
		if got, _ := Classify(c.a, c.t, app); got != c.want {
			t.Errorf("%s: level %d, want %d", c.name, got, c.want)
		}
	}
}

func TestLinuxAndWindowsAppsAreClosedByName(t *testing.T) {
	for name, want := range map[string]string{"cmd.exe": CategoryTerminal, "powershell": CategoryTerminal, "gnome-terminal-server": CategoryTerminal,
		"consent.exe": CategorySecurity, "KeePass.exe": CategoryPassword, "msedge.exe": CategoryBrowser, "Google Chrome Canary": CategoryBrowser} {
		if got := CategoryOf(App{Name: name}); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

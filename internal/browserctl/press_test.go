package browserctl

import "testing"

func TestParseKey(t *testing.T) {
	for _, tc := range []struct {
		in        string
		key, code string
		vk, mods  int
		text      string
	}{
		{"Enter", "Enter", "Enter", 13, 0, "\r"},
		{"enter", "Enter", "Enter", 13, 0, "\r"},
		{"Esc", "Escape", "Escape", 27, 0, ""},
		{"Space", " ", "Space", 32, 0, " "},
		{" ", " ", "Space", 32, 0, " "},
		{"Tab", "Tab", "Tab", 9, 0, ""},
		{"Shift+Tab", "Tab", "Tab", 9, modShift, ""},
		{"a", "a", "KeyA", 65, 0, "a"},
		{"Shift+a", "A", "KeyA", 65, modShift, "A"},
		{"Control+a", "a", "KeyA", 65, modControl, ""},
		{"ctrl+shift+Enter", "Enter", "Enter", 13, modControl | modShift, ""},
		{"+", "+", "", 0, 0, "+"},
		{"Shift++", "+", "", 0, modShift, "+"},
		{"7", "7", "Digit7", 55, 0, "7"},
		{"F5", "F5", "F5", 116, 0, ""},
	} {
		k, err := ParseKey(tc.in)
		want := KeyPress{Raw: tc.in, Key: tc.key, Code: tc.code, VK: tc.vk, Modifiers: tc.mods, Text: tc.text}
		if err != nil || k != want {
			t.Errorf("ParseKey(%q) = %+v, %v; want %+v", tc.in, k, err, want)
		}
	}
	for _, bad := range []string{"", "Entr", "F13", "F1x", "Hyper+a", "Control+"} {
		if k, err := ParseKey(bad); err == nil {
			t.Errorf("ParseKey(%q) = %+v, want an error", bad, k)
		}
	}
}

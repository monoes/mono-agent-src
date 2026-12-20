package chat

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/monomind"
)

// The user's own chat turns, with tools and in coder mode, join monomind's agent mesh only when they
// set MONOMIND_MESH_AUTOJOIN=1.
func TestChatTurnsJoinTheMeshOnlyWhenAsked(t *testing.T) {
	skipWithoutShell(t)
	asOperator(t)
	dbPath := newChatCLITestDB(t)
	record := filepath.Join(t.TempDir(), "mesh")
	bin, _ := writeCoderMonomind(t, `  printf '%s' "${MONOMIND_MESH_AUTOJOIN-unset}" > "`+record+`"`+"\n"+successTranscript)
	withCoderCaps(t, monomind.CoderCapabilities...)
	setCoderSettings(t, dbPath, coderSettings{Enabled: true})
	store := openTestChatStore(t, dbPath)

	for _, ambient := range []string{"", "1", "0"} {
		t.Setenv("MONOMIND_MESH_AUTOJOIN", ambient)
		if ambient == "" {
			os.Unsetenv("MONOMIND_MESH_AUTOJOIN")
		}
		want := "0"
		if ambient == "1" {
			want = "1"
		}
		scoped, err := store.CreateConversationAccess("default", "agent", "general", "claude", "", "", ai.AccessScoped, "", "")
		if err != nil {
			t.Fatal(err)
		}
		coder, err := store.CreateConversationAccess("default", "agent", "general", "claude", "", "", ai.AccessCoding, t.TempDir(), "")
		if err != nil {
			t.Fatal(err)
		}
		for name, args := range map[string][]string{
			"chat":       {"--conversation", scoped.ID, "--turn", "c" + ambient, "--", "hi"},
			"with tools": {"--conversation", scoped.ID, "--turn", "t" + ambient, "--tools", "monoagent:read", "--", "hi"},
			"coder":      {"--conversation", coder.ID, "--turn", "k" + ambient, "--", "hi"},
		} {
			_ = os.Remove(record)
			if out, err := runChatCmd(t, dbPath, bin, args...); err != nil {
				t.Fatalf("%s: %v\n%s", name, err, out)
			}
			got, err := os.ReadFile(record)
			if err != nil {
				t.Fatalf("%s ran no agent exec: %v", name, err)
			}
			if string(got) != want {
				t.Errorf("%s with the user's value %q: turn got %q, want %q", name, ambient, got, want)
			}
		}
	}
}

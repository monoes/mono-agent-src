package vmbox

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

func TestChattyStderrIsNotAFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	r := execRunner{"/bin/sh"}
	if err := r.Run(context.Background(), Cmd{Args: []string{"-c", "head -c 100000 /dev/zero >&2"}}); err != nil {
		t.Fatal(err)
	}
	err := r.Run(context.Background(), Cmd{Args: []string{"-c", "echo why >&2; exit 3"}})
	if err == nil || !strings.Contains(err.Error(), "why") {
		t.Fatal(err)
	}
}

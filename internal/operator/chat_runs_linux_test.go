//go:build linux

package operator

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// A helper process: prints whether a chat without runs started it.
func TestChatRunsHelper(t *testing.T) {
	if os.Getenv("OPERATOR_TEST_CHAT_RUNS_HELPER") == "" {
		t.Skip("helper process")
	}
	ancestorsInTests = true
	ancestorsStopAt, _ = strconv.Atoi(os.Getenv("OPERATOR_TEST_CHAT_RUNS_HELPER"))
	fmt.Printf("without=%v\n", ChatWithoutRuns())
}

// Clearing the environment does not shed the mark of a chat without runs
// while a parent process still carries it.
func TestAParentOfAChatWithoutRunsMarksIt(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	helper := fmt.Sprintf("env -i OPERATOR_TEST_CHAT_RUNS_HELPER=%d %q -test.run='^TestChatRunsHelper$'; true", os.Getpid(), os.Args[0])
	for mark, want := range map[string]string{ChatRunsOff: "without=true", "": "without=false"} {
		cmd := exec.Command(sh, "-c", helper)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), EnvChatRuns + "=" + mark}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), want+"\n") {
			t.Errorf("parent with %s=%q: want %s, %v\n%s", EnvChatRuns, mark, want, err, out)
		}
	}
}

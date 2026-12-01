package operator

import "os"

// EnvChatRuns, set to ChatRunsOff, marks the shell of a chat turn that was
// started without run execution: the command line refuses to start anything
// from it, as the chat's run_workflow tool does. It only ever takes away, so
// it is not one of MarkerEnv's.
const (
	EnvChatRuns = "MONOAGENT_CHAT_RUNS"
	ChatRunsOff = "off"
)

// ChatWithoutRuns reports whether a chat turn without run execution started
// this process: its own environment says so, or on Linux a parent process's.
func ChatWithoutRuns() bool {
	return os.Getenv(EnvChatRuns) == ChatRunsOff || ancestorStartedWith(EnvChatRuns+"="+ChatRunsOff)
}

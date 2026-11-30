package people

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/workflow"
)

// queuedHelp is what compose's and reply's help say about a queued send.
const queuedHelp = "An agent's send waits for the operator's approval in Human in Loop, and nothing has been sent. " +
	"With --json the command then succeeds with {\"queued\": true, \"sent\": false, \"hil_id\": ...}; " +
	"without it, and in a process a workflow step started, it fails and names the item. " +
	"Do not retry it; read the outcome with `hil show <hil_id>`."

// queuedSend is runOutlookNode's error for a send the guard queued for the
// operator's approval instead of running. compose and reply may report it as
// their outcome (reportQueued); every other caller treats it as an error, so
// nothing records the message as sent.
type queuedSend struct {
	ids     []string
	state   string
	message string
}

func (q *queuedSend) Error() string {
	return fmt.Sprintf("prepared but NOT sent: it waits for the operator's approval in Human in Loop (item %s); do not retry or send it another way",
		strings.Join(q.ids, ", "))
}

// newQueuedSend reads the items the guard answered with, or nil when they
// name no approval item.
func newQueuedSend(items []workflow.NodeOutput) *queuedSend {
	q := &queuedSend{state: "pending"}
	for _, out := range items {
		for _, it := range out.Items {
			if id, _ := it.JSON["hil_id"].(string); id != "" {
				q.ids = append(q.ids, id)
				if s, _ := it.JSON["state"].(string); s != "" {
					q.state = s
				}
				if m, _ := it.JSON["message"].(string); m != "" {
					q.message = m
				}
			}
		}
	}
	if len(q.ids) == 0 {
		return nil
	}
	if q.message == "" {
		q.message = q.Error()
	}
	return q
}

// queuedResult is what compose and reply print for a queued send: a success,
// and plainly not a send.
type queuedResult struct {
	Queued bool     `json:"queued"`
	Sent   bool     `json:"sent"`
	HilID  string   `json:"hil_id"`
	HilIDs []string `json:"hil_ids,omitempty"` // when the send became several items
	State  string   `json:"state"`
	// Status and HilRef are those of the message's row in the person's history.
	Status  string `json:"status"`
	HilRef  string `json:"hil_ref"`
	Message string `json:"message"`
}

// reportQueued turns runOutlookNode's error into the command's outcome. A
// queued send succeeds only where a person or an agent reads the result: with
// --json, which says sent false, and outside a workflow step's own process.
// Everywhere else, and for any other error, the error is returned, so that
// what runs on the exit status never takes a queued send for a sent one.
func (d Deps) reportQueued(err error) error {
	var q *queuedSend
	if !errors.As(err, &q) || !d.JSONOutput() || inWorkflowStep() {
		return err
	}
	res := queuedResult{Queued: true, HilID: q.ids[0], State: q.state, Status: "pending_approval", HilRef: q.ids[0], Message: q.message}
	if len(q.ids) > 1 {
		res.HilIDs = q.ids
	}
	return json.NewEncoder(os.Stdout).Encode(res)
}

// inWorkflowStep reports whether a workflow node started this process, or one
// of its parents.
func inWorkflowStep() bool {
	return os.Getenv(workflow.EnvWorkflowRun) != "" || os.Getenv(workflow.EnvRunToken) != "" ||
		strings.Contains(operator.Marker(), workflow.EnvWorkflowRun)
}

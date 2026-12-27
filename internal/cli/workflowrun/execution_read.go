package workflowrun

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/workflow"
	"github.com/spf13/pflag"
)

// executionRead is what `workflow execution` is asked to show: some node
// records (--node, --failed, --no-items), or one page of one item (--item).
type executionRead struct {
	node           string
	failed         bool
	noItems        bool
	input          bool
	item, run      int
	offset, length int
	field          string
}

func (r *executionRead) bind(f *pflag.FlagSet) {
	f.StringVar(&r.node, "node", "", "Show only this node (id or name)")
	f.BoolVar(&r.failed, "failed", false, "Show only the nodes that failed or reported an error")
	f.BoolVar(&r.noItems, "no-items", false, "Leave out the items: statuses and errors only")
	f.IntVar(&r.item, "item", 0, "Read item N of --node whole, a page at a time (numbered from 0)")
	f.IntVar(&r.offset, "offset", 0, "With --item: the byte the page starts at (the last page's next_offset)")
	f.IntVar(&r.length, "limit", workflow.DefaultPageBytes, fmt.Sprintf("With --item: the page's size in bytes (at most %d)", workflow.MaxPageBytes))
	f.StringVar(&r.field, "field", "", "With --item: only the value at this dot path, e.g. body.rows.0")
	f.BoolVar(&r.input, "input", false, "With --item: read the node's input item instead of its output")
	f.IntVar(&r.run, "run", -1, "With --item: which run of a node that ran more than once, from 0 (default the last)")
}

// pageFlags are the flags that ask for a page of one item.
var pageFlags = []string{"item", "offset", "limit", "field", "input", "run"}

// filter drops the node records, and the items, that were not asked for.
func (r executionRead) filter(d *executionDetailJSON) error {
	if r.node == "" && !r.failed && !r.noItems {
		return nil
	}
	nodes := []executionDetailNodeJSON{}
	ran := false
	for _, n := range d.Nodes {
		if r.node != "" && n.NodeID != r.node && n.NodeName != r.node {
			continue
		}
		ran = true
		if r.failed && n.Status != "FAILED" && n.ErrorMessage == "" {
			continue
		}
		if r.noItems {
			n.InputItems, n.OutputItems = nil, nil
		}
		nodes = append(nodes, n)
	}
	if r.node != "" && !ran {
		return clicore.NotFound("no node %q ran in execution %s", r.node, d.ID)
	}
	d.Nodes = nodes
	return nil
}

// nodePage is `workflow execution <id> --node N --item I --json`.
type nodePage struct {
	ExecutionID string `json:"execution_id"`
	NodeID      string `json:"node_id"`
	NodeName    string `json:"node_name"`
	Status      string `json:"status"`
	Runs        int    `json:"runs"`
	workflow.ItemPage
}

// readPage is one page of one item of the node's run, masked as every other
// view of the run masks it.
func (r executionRead) readPage(ctx context.Context, db *sql.DB, profileID, executionID string) (nodePage, error) {
	store := workflow.NewSQLiteWorkflowStore(db)
	exec, err := store.GetExecution(ctx, executionID)
	if err != nil && !errors.Is(err, workflow.ErrExecutionNotFound) {
		return nodePage{}, fmt.Errorf("get execution: %w", err)
	}
	if exec == nil || exec.ProfileID != profileID {
		return nodePage{}, clicore.NotFound("execution %q not found", executionID)
	}
	n, runs, err := workflow.NodeRun(exec.Nodes, r.node, r.run)
	if err != nil {
		return nodePage{}, clicore.NotFound("%v", err)
	}
	var rr *workflow.ReplyRedactor
	if opgate.RefusalFor("workflows") != "" {
		rr = workflow.NewReplyRedactor(ctx, db, executionID)
	}
	items := n.OutputItems
	if r.input {
		items = n.InputItems
	}
	page, err := workflow.PageItem(items, rr, r.item, r.field, r.offset, r.length)
	if err != nil {
		return nodePage{}, clicore.InvalidInput("%s", rr.String(err.Error()))
	}
	return nodePage{ExecutionID: executionID, NodeID: n.NodeID, NodeName: n.NodeName, Status: n.Status, Runs: runs, ItemPage: page}, nil
}

// print writes the page's text, with where it stands on a line before it.
func (p nodePage) print(w io.Writer) {
	end := p.Offset + len(p.Text)
	fmt.Fprintf(w, "Node %s, item %d of %d: bytes %d-%d of %d\n", p.NodeName, p.Item, p.ItemsTotal, p.Offset, end, p.TotalBytes)
	fmt.Fprintln(w, strings.TrimRight(p.Text, "\n"))
	if p.NextOffset > 0 {
		fmt.Fprintf(w, "More: --offset %d\n", p.NextOffset)
	}
}

// wantsPage reports whether any of the page flags was given.
func wantsPage(changed func(string) bool) bool {
	for _, f := range pageFlags {
		if changed(f) {
			return true
		}
	}
	return false
}

// printJSON writes v indented, as the command's --json output.
func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

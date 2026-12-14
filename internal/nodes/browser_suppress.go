package nodes

import (
	"context"
	"fmt"
	"os"

	"github.com/monoes/mono-agent/internal/hilsend"
	"github.com/monoes/mono-agent/internal/workflow"
)

// A browser node that sends (a DM, a comment, a follow) never acts on a
// target a suppressed person stands behind (#1929): the target is left out
// and the run goes on with the others. The send guard (internal/hilsend)
// refuses a run whose every target is suppressed before it gets here; this
// is where the others are dropped, for every caller.

// dropSuppressedTargets is targets without the suppressed ones, and those.
// It fails when none is left, or when People could not be asked.
func dropSuppressedTargets(ctx context.Context, nodeType string, config map[string]interface{}, targets []interface{}) ([]interface{}, []hilsend.Skipped, error) {
	if len(targets) == 0 {
		return targets, nil, nil
	}
	kept, skipped, err := hilsend.DropSuppressedTargets(ctx, nodeType, config, targets)
	if err != nil {
		return nil, nil, workflow.Permanent(fmt.Errorf("checking who may be contacted: %w", err))
	}
	if len(kept) == 0 {
		msg := "not sent: every target must not be contacted"
		if len(skipped) == 1 {
			msg = "not sent: " + skipped[0].Reason
		}
		return nil, skipped, workflow.Permanent(fmt.Errorf("%s", msg))
	}
	for _, s := range skipped {
		fmt.Fprintf(os.Stderr, "Warning: skipped %v: %s\n", targetName(s.Target), s.Reason)
	}
	return kept, skipped, nil
}

// targetName is how a skipped target is named in a warning.
func targetName(t interface{}) interface{} {
	if m, ok := t.(map[string]interface{}); ok {
		for _, k := range []string{"url", "profileUrl", "username", "personId"} {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
	}
	return t
}

// withSkipped tells the node's output items which targets were skipped and
// why, under "skipped_recipients", copying each item it changes.
func withSkipped(outs []workflow.NodeOutput, skipped []hilsend.Skipped) []workflow.NodeOutput {
	if len(skipped) == 0 {
		return outs
	}
	list := make([]interface{}, 0, len(skipped))
	for _, s := range skipped {
		list = append(list, map[string]interface{}{"target": targetName(s.Target), "reason": s.Reason})
	}
	out := make([]workflow.NodeOutput, len(outs))
	copy(out, outs)
	for i, o := range out {
		if o.Handle != "main" && o.Handle != "" {
			continue
		}
		items := make([]workflow.Item, len(o.Items))
		for j, it := range o.Items {
			js := make(map[string]interface{}, len(it.JSON)+1)
			for k, v := range it.JSON {
				js[k] = v
			}
			js["skipped_recipients"] = list
			it.JSON = js
			items[j] = it
		}
		if len(items) == 0 {
			items = []workflow.Item{workflow.NewItem(map[string]interface{}{"skipped_recipients": list})}
		}
		out[i].Items = items
	}
	return out
}

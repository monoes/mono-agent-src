package workflow

import (
	"context"
	"fmt"

	"github.com/monoes/mono-agent/internal/secrets"
	"github.com/monoes/mono-agent/internal/vault"
)

// Step is one execution of a node outside a workflow (`node run`, MCP
// node_run): the items it gets and its config resolved for them.
type Step struct {
	Input  NodeInput
	Config map[string]interface{}
}

// ResolveStep resolves a standalone step's config as the engine resolves a
// node's, so a node behaves alone as it does in a workflow: execute_once and
// execute_once_per_item decide the steps, expressions are evaluated ($node has
// no earlier outputs), and @img and @secret references resolve as far as ctx
// allows (secrets.RefuseResolving, the agent-access grant). The caller marks
// ctx (database, profile, WithUnapprovedStep, secrets.WithAccessNode) before
// calling, runs the guard and the node under that same ctx, and masks what it
// shows (MaskAgentNodeOutputs). cred is the saved connection config carries,
// if any.
func ResolveStep(ctx context.Context, executor NodeExecutor, input NodeInput, cred *CredentialUse, config map[string]interface{}) ([]Step, error) {
	if executeOnce(config) && len(input.Items) > 1 {
		input.Items = input.Items[:1]
	}
	var fields []string
	if resolver, ok := executor.(PerItemConfigResolver); ok {
		fields = resolver.PerItemConfigFields()
	}
	expr := NewExpressionEngine()
	base := ExpressionContext{
		WorkflowID:  input.WorkflowID,
		ExecutionID: input.ExecutionID,
		Node:        input.NodeOutputs,
	}.Prepared()
	step := func(in NodeInput) (Step, error) {
		var first map[string]interface{}
		if len(in.Items) > 0 {
			first = in.Items[0].JSON
		}
		resolved, err := resolveNodeConfig(ctx, expr, executor, cred, config, fields, base.WithJSON(first))
		if err != nil {
			return Step{}, fmt.Errorf("resolve config: %w", err)
		}
		return Step{Input: in, Config: resolved}, nil
	}
	if perItem, _ := configFlag(config, "execute_once_per_item"); !perItem || len(input.Items) < 2 {
		s, err := step(input)
		if err != nil {
			return nil, err
		}
		return []Step{s}, nil
	}
	steps := make([]Step, 0, len(input.Items))
	for i, item := range input.Items {
		in := input
		in.Items = []Item{item}
		in.ItemKeys = []string{input.ItemKey(i)}
		s, err := step(in)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		steps = append(steps, s)
	}
	return steps, nil
}

// MergeOutputs adds the outputs of one step to those of the steps before it,
// handle by handle.
func MergeOutputs(into, add []NodeOutput) []NodeOutput {
next:
	for _, o := range add {
		for i := range into {
			if into[i].Handle == o.Handle {
				into[i].Items = append(into[i].Items[:len(into[i].Items):len(into[i].Items)], o.Items...)
				continue next
			}
		}
		into = append(into, o)
	}
	return into
}

// resolveNodeConfig returns config resolved against exprCtx, leaving config
// as it was: the expressions (the fields executor evaluates per item stay as
// written), the checks of what an expression may not decide, then the @img and
// @secret references ctx allows.
func resolveNodeConfig(ctx context.Context, expr *ExpressionEngine, executor NodeExecutor, cred *CredentialUse, config map[string]interface{}, fields []string, exprCtx ExpressionContext) (map[string]interface{}, error) {
	cfg, _ := cloneConfigValue(config).(map[string]interface{})
	state := extractPerItemFields(cfg, fields)
	resolved, err := expr.ResolveConfig(cfg, exprCtx)
	if err != nil {
		return nil, err
	}
	restorePerItemFields(resolved, state)
	if err := checkStoredFields(executor, config, resolved); err != nil {
		return nil, err
	}
	if err := checkCredentialUse(ctx, executor, cred, config, resolved); err != nil {
		return nil, err
	}
	if db := vault.DBFromContext(ctx); db != nil {
		profile, err := vault.ProfileIDFromContext(ctx)
		if err != nil {
			return nil, fmt.Errorf("ran without a profile: %w", err)
		}
		if err := vault.ResolveConfig(ctx, db, config, resolved); err != nil {
			return nil, err
		}
		if err := secrets.ResolveConfig(ctx, db, profile, config, resolved); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}

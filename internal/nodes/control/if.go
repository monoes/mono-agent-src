package control

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/workflow"
)

// IfNode evaluates a boolean expression and routes items to "true" or "false" output handles.
// Config fields:
//
//	"condition" (string, required): expression evaluated as bool, e.g. "{{gt ($json.count | toFloat) 10}}"
//	"mode" (string, optional): "all" (default) = route all items to same handle, "per_item" = route each item independently
type IfNode struct{}

func (n *IfNode) Type() string { return "core.if" }

// PublishesToThirdParty: core.if sends nothing off this machine (issue #1418).
func (IfNode) PublishesToThirdParty() bool { return false }

// PerItemConfigFields declares that "condition" must not be pre-resolved
// using only the first input item: both "all" mode (which evaluates it once,
// deliberately using item[0]) and "per_item" mode (which evaluates it fresh
// per item below) need the raw template.
func (n *IfNode) PerItemConfigFields() []string { return []string{"condition"} }

func (n *IfNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	condition, _ := config["condition"].(string)
	mode, _ := config["mode"].(string)
	if mode == "" {
		mode = "all"
	}

	engine := workflow.NewExpressionEngine()

	trueItems := make([]workflow.Item, 0)
	falseItems := make([]workflow.Item, 0)

	if mode == "all" {
		// Evaluate condition using the first item's context (or empty if no items).
		exprCtx := input.ItemContext(nil)
		if len(input.Items) > 0 {
			exprCtx.JSON = input.Items[0].JSON
		}

		result, err := engine.EvaluateBool(condition, exprCtx)
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "cannot convert") {
				msg = "expression did not evaluate to a boolean (expected true/false, 1/0, or yes/no)"
			}
			return nil, fmt.Errorf("if condition error: %s", msg)
		}

		if result {
			trueItems = append(trueItems, input.Items...)
		} else {
			falseItems = append(falseItems, input.Items...)
		}
	} else {
		// per_item: evaluate condition for each item independently.
		baseCtx := input.ItemContext(nil).Prepared()
		for _, item := range input.Items {
			exprCtx := baseCtx.WithJSON(item.JSON)

			result, err := engine.EvaluateBool(condition, exprCtx)
			if err != nil {
				msg := err.Error()
				if strings.Contains(msg, "cannot convert") {
					msg = "expression did not evaluate to a boolean (expected true/false, 1/0, or yes/no)"
				}
				return nil, fmt.Errorf("if condition error: %s", msg)
			}

			if result {
				trueItems = append(trueItems, item)
			} else {
				falseItems = append(falseItems, item)
			}
		}
	}

	return []workflow.NodeOutput{
		{Handle: "true", Items: trueItems},
		{Handle: "false", Items: falseItems},
	}, nil
}

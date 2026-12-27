package control

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/monoes/mono-agent/internal/workflow"
)

// RemoveDuplicatesNode deduplicates items by a key field, within one run or
// across runs.
// Config fields:
//
//	"operation" (string, optional): "removeDuplicateInputItems" (default),
//	    "removeItemsRepeatedWithinPreviousExecutions" or "clearDeduplicationHistory"
//	"field" (string, optional): dot-path key field. If empty, deduplicate by entire JSON serialization.
//	"keep"  (string, optional): "first" (default) or "last" (removeDuplicateInputItems only)
//
// removeItemsRepeatedWithinPreviousExecutions and clearDeduplicationHistory
// (remove_duplicates_history.go) also read "dedupeValue", "scope" and "historySize";
// removeItemsRepeatedWithinPreviousExecutions reads "logic" too
// (remove_duplicates_watermark.go).
type RemoveDuplicatesNode struct{}

func (n *RemoveDuplicatesNode) Type() string { return "core.remove_duplicates" }

// PublishesToThirdParty: core.remove_duplicates sends nothing off this machine (issue #1418).
func (RemoveDuplicatesNode) PublishesToThirdParty() bool { return false }

// PerItemConfigFields declares that "dedupeValue" is evaluated once per item.
func (n *RemoveDuplicatesNode) PerItemConfigFields() []string { return []string{"dedupeValue"} }

func (n *RemoveDuplicatesNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	operation, _ := config["operation"].(string)
	switch operation {
	case "", opRemoveInputDuplicates:
	case opRemoveSeenInPreviousRuns:
		return removeSeenInPreviousRuns(ctx, input, config)
	case opClearHistory:
		return clearDedupeHistory(ctx, input, config)
	default:
		return nil, fmt.Errorf("%w: remove_duplicates: unknown operation %q (want %q, %q or %q)", workflow.ErrInvalidConfig,
			operation, opRemoveInputDuplicates, opRemoveSeenInPreviousRuns, opClearHistory)
	}

	field, _ := config["field"].(string)
	keep, _ := config["keep"].(string)
	if keep == "" {
		keep = "first"
	}
	if keep != "first" && keep != "last" {
		return nil, fmt.Errorf("remove_duplicates: 'keep' must be 'first' or 'last', got %q", keep)
	}

	keyOf := func(item workflow.Item) (key string, ok bool, err error) {
		if field != "" {
			val := dotGet(item.JSON, field)
			if val == nil {
				return "", false, nil
			}
			b, err := json.Marshal(val)
			if err != nil {
				return "", false, fmt.Errorf("remove_duplicates: failed to marshal field %q: %w", field, err)
			}
			return string(b), true, nil
		}
		// Entire JSON as key
		b, err := json.Marshal(item.JSON)
		if err != nil {
			return "", false, fmt.Errorf("remove_duplicates: failed to marshal item: %w", err)
		}
		return string(b), true, nil
	}

	if keep == "first" {
		seen := make(map[string]bool)
		result := make([]workflow.Item, 0, len(input.Items))
		foundAny := false
		for _, item := range input.Items {
			k, hasKey, err := keyOf(item)
			if err != nil {
				return nil, err
			}
			if !hasKey {
				result = append(result, item)
				continue
			}
			foundAny = true
			if !seen[k] {
				seen[k] = true
				result = append(result, item)
			}
		}
		if field != "" && len(input.Items) > 0 && !foundAny {
			return nil, fmt.Errorf("remove_duplicates: no input item has field %q", field)
		}
		return []workflow.NodeOutput{{Handle: "main", Items: result}}, nil
	}

	// keep == "last": track last occurrence per key, preserving first-seen slot
	// order for keyed items and original positions for items lacking the field.
	type slot struct {
		keyed bool
		key   string
		item  workflow.Item
	}
	lastSeen := make(map[string]workflow.Item)
	slots := make([]slot, 0, len(input.Items))
	foundAny := false
	for _, item := range input.Items {
		k, hasKey, err := keyOf(item)
		if err != nil {
			return nil, err
		}
		if !hasKey {
			slots = append(slots, slot{keyed: false, item: item})
			continue
		}
		foundAny = true
		if _, exists := lastSeen[k]; !exists {
			slots = append(slots, slot{keyed: true, key: k})
		}
		lastSeen[k] = item
	}
	if field != "" && len(input.Items) > 0 && !foundAny {
		return nil, fmt.Errorf("remove_duplicates: no input item has field %q", field)
	}

	result := make([]workflow.Item, 0, len(slots))
	for _, s := range slots {
		if s.keyed {
			result = append(result, lastSeen[s.key])
		} else {
			result = append(result, s.item)
		}
	}

	return []workflow.NodeOutput{{Handle: "main", Items: result}}, nil
}

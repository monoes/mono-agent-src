package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Reading a run's items whole, a page at a time. Everything here shows an
// item only after it was masked as a whole (credential keys, reply tokens):
// a cut made first could split a value past what masks it.

const (
	truncatedHeadBytes = 2 * 1024 // of an oversized item's JSON, kept in its stub
	truncatedMaxKeys   = 40
	truncatedKeyBytes  = 80
)

// DefaultPageBytes and MaxPageBytes bound one page of an item.
const (
	DefaultPageBytes = 8 * 1024
	MaxPageBytes     = 64 * 1024
)

// ShownItems is items as every execution-output surface shows them:
// credential keys masked, reply tokens hidden (rr; nil for the user's own
// terminal), then each oversized item cut to a stub (TruncateItems).
func ShownItems(items []Item, rr *ReplyRedactor) []Item { return shownItems(items, rr, false) }

// ShownItemsWithHead is ShownItems for the command line: a cut item's stub
// also keeps the start of its JSON.
func ShownItemsWithHead(items []Item, rr *ReplyRedactor) []Item { return shownItems(items, rr, true) }

func shownItems(items []Item, rr *ReplyRedactor, head bool) []Item {
	if items == nil {
		return nil
	}
	return truncateItems(rr.Items(redactEach(items)), head)
}

// redactEach is items with their credential keys masked.
func redactEach(items []Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		out[i] = RedactItemJSON(it)
	}
	return out
}

// truncatedStub stands for an item too large to show: what it was and its
// keys, and with head the start of its JSON.
func truncatedStub(it Item, size int, note string, head bool) map[string]interface{} {
	stub := map[string]interface{}{"truncated": true, "original_bytes": size, "note": note}
	if size == 0 {
		return stub // it could not be encoded
	}
	if raw, err := json.Marshal(it.JSON); err == nil {
		stub["keys"] = shownKeys(it.JSON)
		if head {
			stub["head"] = string(raw[:runeStart(string(raw), truncatedHeadBytes)])
		}
	}
	return stub
}

func shownKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k[:runeStart(k, truncatedKeyBytes)])
	}
	sort.Strings(keys)
	return keys[:min(len(keys), truncatedMaxKeys)]
}

// runeStart is the largest index of at most n at which s can be cut without
// splitting a character.
func runeStart(s string, n int) int {
	if n >= len(s) {
		return len(s)
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// ItemPage is one page of one item of a node's run.
type ItemPage struct {
	Item       int      `json:"item"`
	ItemsTotal int      `json:"items_total"`
	Field      string   `json:"field,omitempty"`
	Keys       []string `json:"keys,omitempty"`   // the item's top-level keys
	Binary     []string `json:"binary,omitempty"` // its binary properties, which are not shown
	Offset     int      `json:"offset"`
	TotalBytes int      `json:"total_bytes"` // of the text paged through
	NextOffset int      `json:"next_offset,omitempty"`
	Text       string   `json:"text"`
}

// PageItem is limit bytes from offset of items[index], masked as ShownItems
// masks it: of its JSON, or of the value at field (a dot path such as
// body.rows.0), a string as it is.
func PageItem(items []Item, rr *ReplyRedactor, index int, field string, offset, limit int) (ItemPage, error) {
	if index < 0 || index >= len(items) {
		return ItemPage{}, fmt.Errorf("item %d: the node has %d item(s), numbered from 0", index, len(items))
	}
	if limit <= 0 {
		limit = DefaultPageBytes
	}
	limit = min(max(limit, utf8.UTFMax), MaxPageBytes)
	if err := checkEncodable(items[index].JSON, 0, nil); err != nil {
		return ItemPage{}, fmt.Errorf("item %d: %w", index, err)
	}
	it := rr.Items(redactEach(items[index : index+1]))[0]
	page := ItemPage{Item: index, ItemsTotal: len(items), Field: field, Keys: shownKeys(it.JSON)}
	for name := range it.Binary {
		page.Binary = append(page.Binary, name)
	}
	slices.Sort(page.Binary)
	var value interface{} = it.JSON
	if field != "" {
		v, err := atPath(it.JSON, field)
		if err != nil {
			return ItemPage{}, fmt.Errorf("item %d: %w", index, err)
		}
		value = v
	}
	text, isText := value.(string)
	if !isText {
		raw, err := json.Marshal(value)
		if err != nil {
			return ItemPage{}, fmt.Errorf("item %d: %w", index, err)
		}
		text = string(raw)
	}
	page.TotalBytes = len(text)
	page.Offset = runeStart(text, max(offset, 0))
	end := runeStart(text, page.Offset+limit)
	page.Text = text[page.Offset:end]
	if end < len(text) {
		page.NextOffset = end
	}
	return page, nil
}

// atPath walks v along a dot path of map keys and list indexes.
func atPath(v interface{}, path string) (interface{}, error) {
	for _, part := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]interface{}:
			next, ok := t[part]
			if !ok {
				return nil, fmt.Errorf("field %q: no key %q (keys: %s)", path, part, strings.Join(shownKeys(t), ", "))
			}
			v = next
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(t) {
				return nil, fmt.Errorf("field %q: %q is not an index of a list of %d", path, part, len(t))
			}
			v = t[i]
		default:
			return nil, fmt.Errorf("field %q: nothing under %q: the value there is not an object or a list", path, part)
		}
	}
	return v, nil
}

// NodeRun picks, among a run's node records, run number `run` (negative: the
// last) of the node named by id or name, and says how many it has.
func NodeRun(nodes []WorkflowExecutionNode, node string, run int) (WorkflowExecutionNode, int, error) {
	var found []WorkflowExecutionNode
	for _, n := range nodes {
		if n.NodeID == node {
			found = append(found, n)
		}
	}
	if len(found) == 0 {
		for _, n := range nodes {
			if n.NodeName == node {
				found = append(found, n)
			}
		}
	}
	if len(found) == 0 {
		var names []string
		for _, n := range nodes {
			if !slices.Contains(names, n.NodeName) {
				names = append(names, n.NodeName)
			}
		}
		return WorkflowExecutionNode{}, 0, fmt.Errorf("no node %q ran in this execution (nodes that did: %s)", node, strings.Join(names, ", "))
	}
	if run < 0 {
		run = len(found) - 1
	}
	if run >= len(found) {
		return WorkflowExecutionNode{}, len(found), fmt.Errorf("node %q ran %d time(s), numbered from 0", node, len(found))
	}
	return found[run], len(found), nil
}

package control

import (
	"context"
	"fmt"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestConvertTypeN8nSpellings(t *testing.T) {
	cases := []struct {
		val  interface{}
		typ  string
		want interface{}
	}{
		{"true", "boolean", true},
		{"no", "Boolean", false},
		{"42", "integer", float64(42)},
		{"1.5", "float", 1.5},
		{`[1,2]`, "array", []interface{}{float64(1), float64(2)}},
		{`{"a":1}`, "object", map[string]interface{}{"a": float64(1)}},
	}
	for _, c := range cases {
		got, err := convertType(c.val, c.typ)
		if err != nil {
			t.Fatalf("convertType(%v, %s): %v", c.val, c.typ, err)
		}
		if fmtVal(got) != fmtVal(c.want) {
			t.Errorf("convertType(%v, %s) = %#v, want %#v", c.val, c.typ, got, c.want)
		}
	}
}

func TestSetNode_StringPreservesDigitsZerosAndBooleans(t *testing.T) {
	node := &SetNode{}
	in := workflow.NodeInput{
		Items: []workflow.Item{{
			JSON: map[string]interface{}{
				"phone":   "4915112345678",
				"long_id": "1234567890123456789",
				"zip":     "00123",
				"version": "1.10",
				"flag":    "true",
			},
		}},
	}
	cfg := map[string]interface{}{
		"include_input": false,
		"assignments": []interface{}{
			map[string]interface{}{"field": "phone", "value": "{{ $json.phone }}", "type": "string"},
			map[string]interface{}{"field": "long_id", "value": "{{ $json.long_id }}"}, // omitted type defaults to string
			map[string]interface{}{"field": "zip", "value": "{{ $json.zip }}", "type": "string"},
			map[string]interface{}{"field": "version", "value": "{{ $json.version }}", "type": "string"},
			map[string]interface{}{"field": "flag_str", "value": "{{ $json.flag }}", "type": "string"},
			map[string]interface{}{"field": "flag_bool", "value": "{{ $json.flag }}", "type": "bool"},
			map[string]interface{}{"field": "num", "value": "42.5", "type": "number"},
			map[string]interface{}{"field": "obj", "value": `{"ok":true}`, "type": "json"},
		},
	}
	out, err := node.Execute(context.Background(), in, cfg)
	if err != nil {
		t.Fatalf("SetNode.Execute: %v", err)
	}
	got := out[0].Items[0].JSON

	wantStrings := map[string]string{
		"phone":    "4915112345678",
		"long_id":  "1234567890123456789",
		"zip":      "00123",
		"version":  "1.10",
		"flag_str": "true",
	}
	for k, want := range wantStrings {
		v, ok := got[k].(string)
		if !ok || v != want {
			t.Errorf("got[%q] = %#v (%T), want %q (string)", k, got[k], got[k], want)
		}
	}
	if b, ok := got["flag_bool"].(bool); !ok || !b {
		t.Errorf("got[flag_bool] = %#v, want true", got["flag_bool"])
	}
	if n, ok := got["num"].(float64); !ok || n != 42.5 {
		t.Errorf("got[num] = %#v, want 42.5", got["num"])
	}
	if m, ok := got["obj"].(map[string]interface{}); !ok || m["ok"] != true {
		t.Errorf("got[obj] = %#v, want map[ok:true]", got["obj"])
	}
}

func fmtVal(v interface{}) string { return fmt.Sprintf("%T %v", v, v) }

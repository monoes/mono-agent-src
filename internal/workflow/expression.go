package workflow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"text/template/parse"
	"time"
)

// bracketIndexPattern matches the documented $node["Name"] / $json["key"]
// bracket-index syntax (see cmd/monoagentcli/ref.go's expression docs) so it
// can be rewritten into Go template's actual index-function syntax before
// parsing — text/template has no native support for `x["key"]`.
var bracketIndexPattern = regexp.MustCompile(`(\$\w+)\["([^"]*)"\]`)

// rewriteBracketIndex rewrites every `$name["key"]` occurrence in tmpl into
// `(index $name "key")`.
func rewriteBracketIndex(tmpl string) string {
	return bracketIndexPattern.ReplaceAllString(tmpl, `(index $1 "$2")`)
}

// preambleVars are the variables a template can use directly without
// referencing dot; each is declared as `$name := .name`.
var preambleVars = []string{
	"json", "node", "items", "workflow", "execution", "env",
	"now", "today", "trigger", "vars", "runIndex", "prevNode",
}

// preambleFor returns the declarations prepended to src: only the variables
// src mentions, because every declaration costs a map lookup on each
// execution. A template that mentions none still gets a trimming no-op, so
// leading whitespace is trimmed the same way either way.
func preambleFor(src string) string {
	var b strings.Builder
	for _, v := range preambleVars {
		if strings.Contains(src, "$"+v) {
			b.WriteString("{{- $" + v + " := ." + v + " -}}")
		}
	}
	if b.Len() == 0 {
		return "{{- /* */ -}}"
	}
	return b.String()
}

// nodeJSONProxy is a map[string]interface{} whose key "json" holds the
// node's first-item JSON map and whose keys "all" and "items" hold every
// item's JSON.  This lets templates use the syntax $node["Name"].json.someKey
// — the template looks up key "json" on the map and then key "someKey" on
// the inner map.
type nodeJSONProxy = map[string]interface{}

// ExpressionEngine evaluates Go text/template expressions against an
// ExpressionContext.  Parsed templates are cached in a sync.Map for
// performance.
type ExpressionEngine struct {
	cache sync.Map // key: template string → *parsedTemplate
	// cached counts the entries of cache; sources past maxCachedTemplates are
	// parsed on every use, so item data embedded in a source cannot grow
	// the daemon's memory without bound.
	cached atomic.Int64
	funcs  template.FuncMap
}

// NewExpressionEngine returns a fully configured ExpressionEngine.
func NewExpressionEngine() *ExpressionEngine {
	e := &ExpressionEngine{}
	e.funcs = e.buildFuncMap()
	addStringMatchFuncs(e.funcs)
	return e
}

// buildFuncMap returns the safe function set exposed to all templates.
func (e *ExpressionEngine) buildFuncMap() template.FuncMap {
	return template.FuncMap{
		noValueFunc: blankNoValue,
		// Encoding
		"json": func(v interface{}) (string, error) {
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			return string(b), nil
		},
		"jsonParse": func(s string) (interface{}, error) {
			var out interface{}
			if err := json.Unmarshal([]byte(s), &out); err != nil {
				return nil, err
			}
			return out, nil
		},

		// Type conversions
		"toString": func(v interface{}) string {
			switch t := v.(type) {
			case nil:
				return ""
			case float64:
				return formatFloat(t, 64)
			case float32:
				return formatFloat(float64(t), 32)
			default:
				return fmt.Sprintf("%v", v)
			}
		},
		"toInt": func(v interface{}) (int64, error) {
			switch t := v.(type) {
			case int:
				return int64(t), nil
			case int8:
				return int64(t), nil
			case int16:
				return int64(t), nil
			case int32:
				return int64(t), nil
			case int64:
				return t, nil
			case uint:
				return int64(t), nil
			case uint8:
				return int64(t), nil
			case uint16:
				return int64(t), nil
			case uint32:
				return int64(t), nil
			case float32:
				return int64(t), nil
			case float64:
				if math.IsNaN(t) || math.IsInf(t, 0) {
					return 0, fmt.Errorf("toInt: cannot convert non-finite float %v", t)
				}
				return int64(t), nil
			case json.Number:
				if i, err := t.Int64(); err == nil {
					return i, nil
				}
				f, err := t.Float64()
				if err != nil {
					return 0, err
				}
				return int64(f), nil
			case string:
				return strconv.ParseInt(strings.TrimSpace(t), 10, 64)
			case bool:
				if t {
					return 1, nil
				}
				return 0, nil
			default:
				return 0, fmt.Errorf("toInt: cannot convert %T", v)
			}
		},
		"toFloat": toFloat,
		"toBool": func(v interface{}) (bool, error) {
			switch t := v.(type) {
			case bool:
				return t, nil
			case int:
				return t != 0, nil
			case int32:
				return t != 0, nil
			case int64:
				return t != 0, nil
			case float32:
				return t != 0, nil
			case float64:
				return t != 0, nil
			case json.Number:
				f, err := t.Float64()
				if err != nil {
					return false, err
				}
				return f != 0, nil
			case string:
				return strconv.ParseBool(strings.TrimSpace(t))
			default:
				return false, fmt.Errorf("toBool: cannot convert %T", v)
			}
		},

		// String operations
		"upper":     strings.ToUpper,
		"lower":     strings.ToLower,
		"trim":      strings.TrimSpace,
		"trimLeft":  func(cutset, s string) string { return strings.TrimLeft(s, cutset) },
		"trimRight": func(cutset, s string) string { return strings.TrimRight(s, cutset) },
		"split":     func(sep, s string) []string { return strings.Split(s, sep) },
		"join": func(sep string, parts interface{}) (string, error) {
			switch p := parts.(type) {
			case nil:
				return "", nil
			case []string:
				return strings.Join(p, sep), nil
			case []interface{}:
				ss := make([]string, len(p))
				for i, el := range p {
					ss[i] = exprStr(el)
				}
				return strings.Join(ss, sep), nil
			default:
				return "", fmt.Errorf("join: expected slice, got %T", parts)
			}
		},
		"replace": func(old, new, s string) string { return strings.ReplaceAll(s, old, new) },

		// Map helpers
		"hasKey": func(m map[string]interface{}, key string) bool {
			if m == nil {
				return false
			}
			_, ok := m[key]
			return ok
		},
		"default": func(def interface{}, v interface{}) interface{} {
			if v == nil {
				return def
			}
			// Also treat zero-value string as absent.
			if s, ok := v.(string); ok && s == "" {
				return def
			}
			return v
		},

		// Time
		"now": func() string {
			return time.Now().UTC().Format(time.RFC3339)
		},

		// Arithmetic (all operate on float64; operands convert as toFloat,
		// so integers from code nodes and $runIndex work too)
		"add": arith(func(a, b float64) (float64, error) { return a + b, nil }),
		"sub": arith(func(a, b float64) (float64, error) { return a - b, nil }),
		"mul": arith(func(a, b float64) (float64, error) { return a * b, nil }),
		"div": arith(func(a, b float64) (float64, error) {
			if b == 0 {
				return 0, fmt.Errorf("div: division by zero")
			}
			return a / b, nil
		}),

		// Comparisons: override Go's text/template builtins so numeric
		// operands of different Go types (e.g. JSON float64 vs integer
		// literal 200) compare instead of failing with a type mismatch.
		"eq": cmpEq,
		"ne": cmpNe,
		"lt": cmpLt,
		"le": cmpLe,
		"gt": cmpGt,
		"ge": cmpGe,

		// Collection helpers
		"len": func(v interface{}) (int, error) {
			if v == nil {
				return 0, nil
			}
			switch t := v.(type) {
			case string:
				return len(t), nil
			case []interface{}:
				return len(t), nil
			case []string:
				return len(t), nil
			case []map[string]interface{}:
				return len(t), nil
			case map[string]interface{}:
				return len(t), nil
			case map[string]string:
				return len(t), nil
			default:
				rv := reflect.ValueOf(v)
				switch rv.Kind() {
				case reflect.Slice, reflect.Array, reflect.Map, reflect.String:
					return rv.Len(), nil
				}
				return 0, fmt.Errorf("len: unsupported type %T", v)
			}
		},
		// index provides explicit slice/map indexing (supplements the built-in).
		"index": func(collection interface{}, key interface{}) (interface{}, error) {
			if collection == nil {
				return nil, nil
			}
			switch c := collection.(type) {
			case []interface{}:
				idx, err := toIndexInt(key)
				if err != nil {
					return nil, err
				}
				if idx < 0 || idx >= len(c) {
					return nil, nil
				}
				return c[idx], nil
			case []string:
				idx, err := toIndexInt(key)
				if err != nil {
					return nil, err
				}
				if idx < 0 || idx >= len(c) {
					return nil, nil
				}
				return c[idx], nil
			case []map[string]interface{}:
				idx, err := toIndexInt(key)
				if err != nil {
					return nil, err
				}
				if idx < 0 || idx >= len(c) {
					return nil, nil
				}
				return c[idx], nil
			case map[string]interface{}:
				k, ok := key.(string)
				if !ok {
					return nil, fmt.Errorf("index: map key must be string, got %T", key)
				}
				return c[k], nil
			case map[string]string:
				k, ok := key.(string)
				if !ok {
					return nil, fmt.Errorf("index: map key must be string, got %T", key)
				}
				return c[k], nil
			default:
				return nil, fmt.Errorf("index: unsupported collection type %T", collection)
			}
		},
	}
}

// toIndexInt converts an arbitrary key value to an integer slice index.
func toIndexInt(key interface{}) (int, error) {
	switch k := key.(type) {
	case int:
		return k, nil
	case int32:
		return int(k), nil
	case int64:
		return int(k), nil
	case float64:
		return int(k), nil
	case json.Number:
		n, err := k.Int64()
		if err != nil {
			return 0, fmt.Errorf("index: invalid index %q", k.String())
		}
		return int(n), nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil {
			return 0, fmt.Errorf("index: invalid index %q", k)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("index: unsupported key type %T", key)
	}
}

// maxCachedTemplates bounds the parsed-template cache.
const maxCachedTemplates = 2048

// parse returns a cached *parsedTemplate for the given source string.
// A preamble is prepended so $json/$node/... variables are available.
func (e *ExpressionEngine) parse(src string) (*parsedTemplate, error) {
	if v, ok := e.cache.Load(src); ok {
		return v.(*parsedTemplate), nil
	}
	body := rewriteBracketIndex(src)
	pre := preambleFor(body)
	full := pre + body
	t, err := template.New("").
		Option("missingkey=zero").
		Funcs(e.funcs).
		Parse(full)
	if err != nil {
		return nil, fmt.Errorf("expression: parse error in %q: %w", src, err)
	}
	for _, tt := range t.Templates() {
		if tt.Tree != nil {
			blankMissingValues(tt.Tree, tt.Tree.Root)
		}
	}
	p := &parsedTemplate{t: t, needs: needsOf(t, len(pre))}
	if e.cached.Load() < maxCachedTemplates {
		if _, loaded := e.cache.LoadOrStore(src, p); !loaded {
			e.cached.Add(1)
		}
	}
	return p, nil
}

// noValueFunc is the function blankMissingValues appends to every printed
// pipeline. The leading underscore keeps it out of the documented set.
const noValueFunc = "_blankNoValue"

// formatFloat renders finite floating-point numbers in plain decimal form
// unless their magnitude is extreme (abs >= 1e21 or non-zero abs < 1e-6,
// matching JavaScript's Number.prototype.toString). This prevents whole
// numbers decoded from JSON (IDs like 12345678, amounts like 1000000) from
// rendering in scientific notation (1.2345678e+07, 1e+06).
func formatFloat(v float64, bitSize int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', -1, bitSize)
	}
	abs := math.Abs(v)
	if abs != 0 && (abs >= 1e21 || abs < 1e-6) {
		return strconv.FormatFloat(v, 'g', -1, bitSize)
	}
	return strconv.FormatFloat(v, 'f', -1, bitSize)
}

// blankNoValue turns a missing value into the empty string and formats
// floating-point values without scientific notation for ordinary magnitudes.
// text/template prints a nil interface — a key missing from a map, even with
// missingkey=zero, or a JSON null — as the literal "<no value>", which then
// passed required-input checks as if it were real data: a search node ran
// with the keyword "<no value>" and reported success.
func blankNoValue(v interface{}) interface{} {
	switch t := v.(type) {
	case nil:
		return ""
	case float64:
		return formatFloat(t, 64)
	case float32:
		return formatFloat(float64(t), 32)
	default:
		return v
	}
}

// blankMissingValues appends noValueFunc to the pipeline of every action
// that prints, so a missing value renders as "". Conditions ({{ if }},
// {{ with }}, {{ range }}) and variable declarations are left alone: they
// still see the missing value as absent, so `{{ if $json.limit }}` keeps
// falling through to its else branch.
func blankMissingValues(tree *parse.Tree, n parse.Node) {
	switch x := n.(type) {
	case *parse.ListNode:
		if x == nil {
			return
		}
		for _, c := range x.Nodes {
			blankMissingValues(tree, c)
		}
	case *parse.ActionNode:
		if x.Pipe == nil || len(x.Pipe.Decl) > 0 {
			return
		}
		ident := parse.NewIdentifier(noValueFunc).SetTree(tree).SetPos(x.Pos)
		x.Pipe.Cmds = append(x.Pipe.Cmds, &parse.CommandNode{NodeType: parse.NodeCommand, Pos: x.Pos, Args: []parse.Node{ident}})
	case *parse.IfNode:
		blankMissingValues(tree, x.List)
		blankMissingValues(tree, x.ElseList)
	case *parse.RangeNode:
		blankMissingValues(tree, x.List)
		blankMissingValues(tree, x.ElseList)
	case *parse.WithNode:
		blankMissingValues(tree, x.List)
		blankMissingValues(tree, x.ElseList)
	}
}

// EvaluateString evaluates a template string against the given context.
// Strings that contain no {{ }} delimiters are returned as-is without parsing.
func (e *ExpressionEngine) EvaluateString(tmpl string, ctx ExpressionContext) (string, error) {
	if !strings.Contains(tmpl, "{{") {
		return tmpl, nil
	}

	p, err := e.parse(tmpl)
	if err != nil {
		return "", err
	}

	data := buildData(ctx, p.needs)

	var buf bytes.Buffer
	if err := p.t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("expression: execute error: %w", err)
	}
	return buf.String(), nil
}

// EvaluateBool evaluates a template string and converts the result to bool.
func (e *ExpressionEngine) EvaluateBool(tmpl string, ctx ExpressionContext) (bool, error) {
	s, err := e.EvaluateString(tmpl, ctx)
	if err != nil {
		return false, err
	}
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no", "":
		return false, nil
	}
	// Report the rendered result's type and length only — the rendered
	// string may be (or contain) a secret, and must not appear in errors.
	return false, fmt.Errorf("expression: cannot convert value (type %T, len %d) to bool", s, len(s))
}

// EvaluateValue evaluates a template and returns the raw interface{} result.
// The output is parsed as JSON when possible; otherwise the raw string is returned.
func (e *ExpressionEngine) EvaluateValue(tmpl string, ctx ExpressionContext) (interface{}, error) {
	s, err := e.EvaluateString(tmpl, ctx)
	if err != nil {
		return nil, err
	}
	s = strings.TrimSpace(s)
	var out interface{}
	if jsonErr := json.Unmarshal([]byte(s), &out); jsonErr == nil {
		return out, nil
	}
	return s, nil
}

// ResolveConfig walks a config map and evaluates all string values as
// templates.  Non-string values pass through unchanged.  Nested maps and
// slices are recursively resolved.  An unprepared ctx is prepared once for
// the whole walk, so the per-node template data is built at most once.
func (e *ExpressionEngine) ResolveConfig(config map[string]interface{}, ctx ExpressionContext) (map[string]interface{}, error) {
	if ctx.base == nil {
		ctx = ctx.Prepared()
	}
	out := make(map[string]interface{}, len(config))
	for k, v := range config {
		resolved, err := e.resolveValue(v, ctx)
		if err != nil {
			return nil, fmt.Errorf("expression: resolving key %q: %w", k, err)
		}
		out[k] = resolved
	}
	return out, nil
}

// resolveValue recursively resolves a single value.
func (e *ExpressionEngine) resolveValue(v interface{}, ctx ExpressionContext) (interface{}, error) {
	switch t := v.(type) {
	case string:
		// Only a string that actually contains template syntax was subject to
		// evaluation; EvaluateString returns any other string unchanged. A
		// static literal (e.g. a hardcoded JSON-formatted default) that never
		// had "{{" in it must pass through as-is and must NOT be reinterpreted
		// as JSON below just because it happens to look like an array/object —
		// that would silently coerce its Go type out from under node code that
		// expects a plain string.
		hadTemplate := strings.Contains(t, "{{")
		s, err := e.EvaluateString(t, ctx)
		if err != nil {
			return nil, err
		}
		// If the template evaluation produced a string that looks like a JSON
		// array or object, try to parse it back to a native Go value so that
		// downstream nodes receive the correct type (e.g. []interface{}
		// instead of a raw string).
		if hadTemplate {
			trimmed := strings.TrimSpace(s)
			if len(trimmed) > 0 && (trimmed[0] == '[' || trimmed[0] == '{') {
				var parsed interface{}
				if json.Unmarshal([]byte(trimmed), &parsed) == nil {
					return parsed, nil
				}
			}
		}
		return s, nil
	case map[string]interface{}:
		return e.ResolveConfig(t, ctx)
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, elem := range t {
			resolved, err := e.resolveValue(elem, ctx)
			if err != nil {
				return nil, fmt.Errorf("expression: resolving slice index %d: %w", i, err)
			}
			out[i] = resolved
		}
		return out, nil
	default:
		return v, nil
	}
}

// ResolveItem walks an Item's JSON map and evaluates all string values as
// templates, returning a new Item with resolved values.
func (e *ExpressionEngine) ResolveItem(item Item, ctx ExpressionContext) (Item, error) {
	resolved, err := e.ResolveConfig(item.JSON, ctx)
	if err != nil {
		return Item{}, err
	}
	return Item{
		JSON:   resolved,
		Binary: item.Binary,
	}, nil
}

func toFloat(v interface{}) (float64, error) {
	switch t := v.(type) {
	case int:
		return float64(t), nil
	case int8:
		return float64(t), nil
	case int16:
		return float64(t), nil
	case int32:
		return float64(t), nil
	case int64:
		return float64(t), nil
	case uint:
		return float64(t), nil
	case uint8:
		return float64(t), nil
	case uint16:
		return float64(t), nil
	case uint32:
		return float64(t), nil
	case uint64:
		return float64(t), nil
	case float32:
		return float64(t), nil
	case float64:
		return t, nil
	case json.Number:
		return t.Float64()
	case string:
		return strconv.ParseFloat(strings.TrimSpace(t), 64)
	case bool:
		if t {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, fmt.Errorf("toFloat: cannot convert %T", v)
	}
}

// arith lifts a float64 operation to operands of any number type.
func arith(op func(a, b float64) (float64, error)) func(a, b interface{}) (float64, error) {
	return func(a, b interface{}) (float64, error) {
		x, err := toFloat(a)
		if err != nil {
			return 0, err
		}
		y, err := toFloat(b)
		if err != nil {
			return 0, err
		}
		return op(x, y)
	}
}

type cmpKind int

const (
	cmpInvalid cmpKind = iota
	cmpBool
	cmpInt
	cmpUint
	cmpFloat
	cmpString
	cmpOther
)

func classifyCmp(v interface{}) (reflect.Value, cmpKind) {
	if v == nil {
		return reflect.Value{}, cmpInvalid
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		return rv, cmpBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv, cmpInt
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv, cmpUint
	case reflect.Float32, reflect.Float64:
		return rv, cmpFloat
	case reflect.String:
		return rv, cmpString
	default:
		return rv, cmpOther
	}
}

func isNumericKind(k cmpKind) bool {
	return k == cmpInt || k == cmpUint || k == cmpFloat
}

func numericFloat(rv reflect.Value, k cmpKind) float64 {
	switch k {
	case cmpInt:
		return float64(rv.Int())
	case cmpUint:
		return float64(rv.Uint())
	default:
		return rv.Float()
	}
}

func cmpEqPair(a, b interface{}) (bool, error) {
	ra, ka := classifyCmp(a)
	rb, kb := classifyCmp(b)
	if ka == cmpInvalid || kb == cmpInvalid {
		return ka == kb, nil
	}
	if isNumericKind(ka) && isNumericKind(kb) {
		if ka == cmpInt && kb == cmpInt {
			return ra.Int() == rb.Int(), nil
		}
		if ka == cmpUint && kb == cmpUint {
			return ra.Uint() == rb.Uint(), nil
		}
		return numericFloat(ra, ka) == numericFloat(rb, kb), nil
	}
	if ka != kb {
		return false, fmt.Errorf("incompatible types for comparison: %T and %T", a, b)
	}
	switch ka {
	case cmpBool:
		return ra.Bool() == rb.Bool(), nil
	case cmpString:
		return ra.String() == rb.String(), nil
	default:
		if ra.Type().Comparable() && rb.Type().Comparable() && ra.Type() == rb.Type() {
			return ra.Interface() == rb.Interface(), nil
		}
		return false, fmt.Errorf("incompatible types for comparison: %T and %T", a, b)
	}
}

func cmpEq(arg1 interface{}, arg2 ...interface{}) (bool, error) {
	if len(arg2) == 0 {
		return false, fmt.Errorf("missing argument for comparison")
	}
	for _, arg := range arg2 {
		eq, err := cmpEqPair(arg1, arg)
		if err != nil {
			return false, err
		}
		if eq {
			return true, nil
		}
	}
	return false, nil
}

func cmpNe(a, b interface{}) (bool, error) {
	eq, err := cmpEqPair(a, b)
	if err != nil {
		return false, err
	}
	return !eq, nil
}

type orderOp int

const (
	opLt orderOp = iota
	opLe
	opGt
	opGe
)

func cmpOrder(a, b interface{}, op orderOp) (bool, error) {
	ra, ka := classifyCmp(a)
	rb, kb := classifyCmp(b)
	if isNumericKind(ka) && isNumericKind(kb) {
		if ka == cmpInt && kb == cmpInt {
			x, y := ra.Int(), rb.Int()
			switch op {
			case opLt:
				return x < y, nil
			case opLe:
				return x <= y, nil
			case opGt:
				return x > y, nil
			case opGe:
				return x >= y, nil
			}
		}
		if ka == cmpUint && kb == cmpUint {
			x, y := ra.Uint(), rb.Uint()
			switch op {
			case opLt:
				return x < y, nil
			case opLe:
				return x <= y, nil
			case opGt:
				return x > y, nil
			case opGe:
				return x >= y, nil
			}
		}
		x, y := numericFloat(ra, ka), numericFloat(rb, kb)
		switch op {
		case opLt:
			return x < y, nil
		case opLe:
			return x <= y, nil
		case opGt:
			return x > y, nil
		case opGe:
			return x >= y, nil
		}
	}
	if ka == cmpString && kb == cmpString {
		x, y := ra.String(), rb.String()
		switch op {
		case opLt:
			return x < y, nil
		case opLe:
			return x <= y, nil
		case opGt:
			return x > y, nil
		case opGe:
			return x >= y, nil
		}
	}
	return false, fmt.Errorf("incompatible types for comparison: %T and %T", a, b)
}

func cmpLt(a, b interface{}) (bool, error) { return cmpOrder(a, b, opLt) }
func cmpLe(a, b interface{}) (bool, error) { return cmpOrder(a, b, opLe) }
func cmpGt(a, b interface{}) (bool, error) { return cmpOrder(a, b, opGt) }
func cmpGe(a, b interface{}) (bool, error) { return cmpOrder(a, b, opGe) }

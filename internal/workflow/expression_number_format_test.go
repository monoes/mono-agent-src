package workflow

import (
	"testing"
)

func TestExpressionFormatFloat(t *testing.T) {
	e := NewExpressionEngine()
	cases := []struct {
		name string
		tmpl string
		val  interface{}
		want string
	}{
		{"million", "{{ $json.v }}", float64(1000000), "1000000"},
		{"negative million", "{{ $json.v }}", float64(-1000000), "-1000000"},
		{"eight-digit id", "/users/{{ $json.v }}", float64(12345678), "/users/12345678"},
		{"decimal", "{{ $json.v }}", float64(3.14), "3.14"},
		{"zero", "{{ $json.v }}", float64(0), "0"},
		{"float32 million", "{{ $json.v }}", float32(1000000), "1000000"},
		{"small threshold plain", "{{ $json.v }}", float64(1e-6), "0.000001"},
		{"extreme small exponent", "{{ $json.v }}", float64(1e-7), "1e-07"},
		{"large threshold plain", "{{ $json.v }}", float64(1e20), "100000000000000000000"},
		{"extreme large exponent", "{{ $json.v }}", float64(1e21), "1e+21"},
		{"toString million", "{{ toString $json.v }}", float64(1000000), "1000000"},
		{"toString id", "{{ $json.v | toString }}", float64(12345678), "12345678"},
		{"toString float32", "{{ toString $json.v }}", float32(1000000), "1000000"},
		{"toString extreme", "{{ toString $json.v }}", float64(1e21), "1e+21"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.EvaluateString(tc.tmpl, ExpressionContext{
				JSON: map[string]interface{}{"v": tc.val},
			})
			if err != nil {
				t.Fatalf("EvaluateString(%q): %v", tc.tmpl, err)
			}
			if got != tc.want {
				t.Errorf("EvaluateString(%q) = %q, want %q", tc.tmpl, got, tc.want)
			}
		})
	}
}

func TestExpressionNumericComparisons(t *testing.T) {
	e := NewExpressionEngine()
	cases := []struct {
		name    string
		tmpl    string
		json    map[string]interface{}
		want    bool
		wantErr bool
	}{
		{"eq float64 int true", "{{ eq $json.status 200 }}", map[string]interface{}{"status": float64(200)}, true, false},
		{"eq float64 int false", "{{ eq $json.status 200 }}", map[string]interface{}{"status": float64(404)}, false, false},
		{"eq variadic match", "{{ eq $json.status 200 201 204 }}", map[string]interface{}{"status": float64(201)}, true, false},
		{"eq variadic no match", "{{ eq $json.status 200 201 }}", map[string]interface{}{"status": float64(500)}, false, false},
		{"ne float64 int", "{{ ne $json.status 200 }}", map[string]interface{}{"status": float64(500)}, true, false},
		{"gt float64 int true", "{{ gt $json.age 18 }}", map[string]interface{}{"age": float64(25)}, true, false},
		{"gt float64 int false", "{{ gt $json.age 18 }}", map[string]interface{}{"age": float64(18)}, false, false},
		{"ge float64 int", "{{ ge $json.age 18 }}", map[string]interface{}{"age": float64(18)}, true, false},
		{"lt float64 int", "{{ lt $json.age 18 }}", map[string]interface{}{"age": float64(17.5)}, true, false},
		{"le float64 int", "{{ le $json.age 18 }}", map[string]interface{}{"age": float64(18)}, true, false},
		{"eq string", `{{ eq $json.status "active" }}`, map[string]interface{}{"status": "active"}, true, false},
		{"lt string", `{{ lt $json.a "b" }}`, map[string]interface{}{"a": "a"}, true, false},
		{"eq missing nil", `{{ eq $json.missing "active" }}`, map[string]interface{}{}, false, false},
		{"ne missing nil", `{{ ne $json.missing "active" }}`, map[string]interface{}{}, true, false},
		{"incompatible string vs int", `{{ eq $json.status 200 }}`, map[string]interface{}{"status": "200"}, false, true},
		{"incompatible order nil", `{{ gt $json.missing 10 }}`, map[string]interface{}{}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.EvaluateBool(tc.tmpl, ExpressionContext{JSON: tc.json})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("EvaluateBool(%q): expected error, got %v", tc.tmpl, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("EvaluateBool(%q): unexpected error: %v", tc.tmpl, err)
			}
			if got != tc.want {
				t.Errorf("EvaluateBool(%q) = %v, want %v", tc.tmpl, got, tc.want)
			}
		})
	}
}

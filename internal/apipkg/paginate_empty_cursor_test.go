package apipkg

import (
	"fmt"
	"net/http"
	"testing"
)

func TestPaginateCursorContinuesAcrossEmptyPage(t *testing.T) {
	p := mustParse(t, pkgJSON(`{"resource":"","operation":"scan","title":"Scan","method":"GET","path":"/scan",
	  "fields":[{"key":"returnAll","label":"All","type":"boolean","default":false},{"key":"limit","label":"Limit","type":"number","default":50}],
	  "pagination":{"type":"cursor","cursor_param":"cursor","cursor_path":"LastEvaluatedKey","limit_param":"limit","page_size":100,"results_path":"Items"}}`))
	seen := pagedServer(t, func(n int, r *http.Request, w http.ResponseWriter) {
		if n == 1 {
			fmt.Fprint(w, `{"Items":[],"LastEvaluatedKey":"k1"}`)
			return
		}
		fmt.Fprint(w, `{"Items":[{"id":"match-1"}]}`)
	})
	items, err := runPackageOp(p, map[string]any{"operation": "scan", "returnAll": true}, cred, nil)
	if err != nil {
		t.Fatalf("runPackageOp: %v", err)
	}
	if len(*seen) != 2 {
		t.Fatalf("requests = %d, want 2", len(*seen))
	}
	if len(items) != 1 || items[0].JSON["id"] != "match-1" {
		t.Fatalf("items = %+v, want [match-1]", items)
	}
}

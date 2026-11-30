package peoplenodes

import (
	"context"
	"testing"

	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// A configured template that renders empty (the item lacks the key) or fails
// leaves the stored value as it is: the template's own text is never saved.
func TestPeopleSaveNeverStoresTemplateText(t *testing.T) {
	db := setupTestDB(t)
	defer db.Close()
	SetGlobalPeopleDB(db)
	node := &PeopleSaveNode{}
	ctx := vault.ContextWithProfileID(context.Background(), "default")
	save := func(user string, item, config map[string]interface{}) map[string]interface{} {
		t.Helper()
		item["profile_url"] = "https://www.linkedin.com/in/" + user + "/"
		out, err := node.Execute(ctx, workflow.NodeInput{Items: []workflow.Item{workflow.NewItem(item)}}, config)
		if err != nil {
			t.Fatal(err)
		}
		return out[0].Items[0].JSON
	}
	row := func(user string) (got [3]string) {
		t.Helper()
		if err := db.QueryRow(`SELECT COALESCE(introduction,''), COALESCE(category,''), COALESCE(job_title,'') FROM people WHERE platform_username = ?`, user).
			Scan(&got[0], &got[1], &got[2]); err != nil {
			t.Fatal(err)
		}
		return got
	}
	templates := map[string]interface{}{"introduction": "{{ $json.intro }}", "category": "{{ $json.stage }}", "job_title": "{{ $json.role }}"}

	save("ada", map[string]interface{}{"intro": "Hi Ada", "stage": "pending_approval", "role": "Engineer"}, templates)
	want := [3]string{"Hi Ada", "pending_approval", "Engineer"}
	if got := row("ada"); got != want {
		t.Fatalf("rendered values: %q", got)
	}
	out := save("ada", map[string]interface{}{}, templates)
	if got := row("ada"); got != want {
		t.Fatalf("after templates that render empty: %q, want %q", got, want)
	}
	if out["introduction"] != nil || out["category"] != nil {
		t.Fatalf("the output item carries template text: %v", out)
	}
	broken := map[string]interface{}{"introduction": "{{ index $json.list 3 }}", "category": "{{ nosuch }}", "job_title": "{{ .a.b.c"}
	save("ada", map[string]interface{}{"list": []interface{}{}}, broken)
	if got := row("ada"); got != want {
		t.Fatalf("after templates that fail: %q, want %q", got, want)
	}

	save("bob", map[string]interface{}{}, templates)
	if got := row("bob"); got != [3]string{} {
		t.Fatalf("a new person got template text: %q", got)
	}
	// A plain value is saved as written.
	save("bob", map[string]interface{}{}, map[string]interface{}{"introduction": "Hello", "category": "lead", "job_title": "CTO"})
	if got := row("bob"); got != [3]string{"Hello", "lead", "CTO"} {
		t.Fatalf("plain values: %q", got)
	}
}

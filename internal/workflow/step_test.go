package workflow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/testdb"
	"github.com/monoes/mono-agent/internal/testhome"
	"github.com/monoes/mono-agent/internal/vault"
)

type heldFieldNode struct{}

func (heldFieldNode) Type() string                  { return "test.held" }
func (heldFieldNode) PerItemConfigFields() []string { return []string{"value"} }
func (heldFieldNode) Execute(context.Context, NodeInput, map[string]interface{}) ([]NodeOutput, error) {
	return nil, nil
}

func TestResolveStepResolvesAsTheEngineDoes(t *testing.T) {
	db := testdb.Open(t).DB
	ctx := vault.ContextWithProfileID(vault.ContextWithDB(context.Background(), db), "default")
	src := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(src, []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testhome.SetHome(t, t.TempDir())
	ref, err := vault.Register(ctx, db, src, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	vault.Wait()
	config := map[string]interface{}{"name": "{{ $json.n }}", "value": "{{ $json.n }}", "image": "@" + ref}
	input := NodeInput{Items: []Item{NewItem(map[string]interface{}{"n": "first"}), NewItem(map[string]interface{}{"n": "second"})}}

	steps, err := ResolveStep(ctx, heldFieldNode{}, input, nil, config)
	if err != nil || len(steps) != 1 {
		t.Fatalf("ResolveStep: %v, %d steps", err, len(steps))
	}
	got := steps[0].Config
	if got["name"] != "first" || got["value"] != "{{ $json.n }}" {
		t.Errorf("batch config = %v: want name from the first item and value left to the node", got)
	}
	if p, _ := got["image"].(string); !filepath.IsAbs(p) {
		t.Errorf("image = %v, want the vault file's path", got["image"])
	}
	if config["name"] != "{{ $json.n }}" {
		t.Errorf("the config as written changed: %v", config)
	}

	config["execute_once_per_item"] = true
	steps, err = ResolveStep(ctx, heldFieldNode{}, input, nil, config)
	if err != nil || len(steps) != 2 || steps[1].Config["name"] != "second" || len(steps[1].Input.Items) != 1 {
		t.Fatalf("per item: %v, %+v", err, steps)
	}
	delete(config, "execute_once_per_item")
	config["execute_once"] = true
	steps, err = ResolveStep(ctx, heldFieldNode{}, input, nil, config)
	if err != nil || len(steps) != 1 || len(steps[0].Input.Items) != 1 {
		t.Fatalf("execute once: %v, %+v", err, steps)
	}

	// An @img reference an expression produced is data, which resolves for nobody.
	_, err = ResolveStep(ctx, heldFieldNode{}, NodeInput{Items: []Item{NewItem(map[string]interface{}{"i": config["image"]})}}, nil,
		map[string]interface{}{"image": "{{ $json.i }}"})
	if !errors.Is(err, vault.ErrDataReference) {
		t.Fatalf("an @img reference from the data: %v", err)
	}
}

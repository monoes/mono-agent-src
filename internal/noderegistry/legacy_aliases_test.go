package noderegistry

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestLegacyAliasTargetsRegistered(t *testing.T) {
	reg := Build(nil)
	for legacy, target := range workflow.LegacyNodeTypes() {
		if _, ok := reg.Get(target); !ok {
			t.Errorf("legacy alias %q points to unregistered node type %q", legacy, target)
		}
		if _, ok := reg.Get(legacy); !ok {
			t.Errorf("legacy alias %q is not registered in registry", legacy)
		}
	}
}

func TestMCPDocsNodeTypesRegistered(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "mcp", "docs.go"))
	if err != nil {
		t.Fatalf("read internal/mcp/docs.go: %v", err)
	}
	src := string(raw)
	start := strings.Index(src, `"nodes": `+"`")
	if start < 0 {
		t.Fatal(`could not find "nodes" topic in internal/mcp/docs.go`)
	}
	rest := src[start+len(`"nodes": `+"`"):]
	end := strings.Index(rest, "`")
	if end < 0 {
		t.Fatal(`unterminated "nodes" topic in internal/mcp/docs.go`)
	}
	nodesDoc := rest[:end]

	reg := Build(nil)
	re := regexp.MustCompile(`\b(core|http|system|data|db|comm|service|people|agent|ai|vault|vector)\.[a-z][a-z0-9_]*\b`)
	matches := re.FindAllString(nodesDoc, -1)
	if len(matches) == 0 {
		t.Fatal("expected to find node types in MCP nodes doc")
	}
	seen := map[string]bool{}
	for _, typ := range matches {
		if seen[typ] {
			continue
		}
		seen[typ] = true
		if _, ok := reg.Get(typ); !ok {
			t.Errorf("MCP docs lists unregistered node type %q", typ)
		}
	}
}

package workflowtemplates

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/noderegistry"
	"github.com/monoes/mono-agent/internal/workflow"
)

func workflowFromFile(wfFile workflow.WorkflowFile) *workflow.Workflow {
	wf := &workflow.Workflow{
		Name:        wfFile.Name,
		Description: wfFile.Description,
		IsActive:    wfFile.IsActive,
		Version:     wfFile.Version,
	}
	for _, fn := range wfFile.Nodes {
		cfg := fn.Config
		if cfg == nil {
			cfg = map[string]interface{}{}
		}
		wf.Nodes = append(wf.Nodes, workflow.WorkflowNode{
			ID:        fn.ID,
			Type:      fn.Type,
			Name:      fn.Name,
			PositionX: fn.Position.X,
			PositionY: fn.Position.Y,
			Disabled:  fn.Disabled,
			Config:    cfg,
		})
	}
	for _, fe := range wfFile.Connections {
		sh := fe.SourceHandle
		if sh == "" {
			sh = "main"
		}
		th := fe.TargetHandle
		if th == "" {
			th = "main"
		}
		wf.Connections = append(wf.Connections, workflow.WorkflowConnection{
			ID:           fe.ID,
			SourceNodeID: fe.Source,
			SourceHandle: sh,
			TargetNodeID: fe.Target,
			TargetHandle: th,
		})
	}
	return wf
}

func TestValidateAllTemplatesAndExamples(t *testing.T) {
	reg := noderegistry.Build(nil)
	t.Cleanup(func() { workflow.SetExecGuard(nil) })

	known := func(nodeType string) bool {
		if strings.HasPrefix(nodeType, "trigger.") || strings.HasPrefix(nodeType, "gemini.") {
			return true
		}
		return reg.Has(nodeType)
	}

	t.Run("templates", func(t *testing.T) {
		for _, meta := range workflow.ListTemplates() {
			tmpl, ok := workflow.GetTemplate(meta.ID)
			if !ok {
				t.Fatalf("template %q missing", meta.ID)
			}
			rep := workflow.ValidateWorkflow(workflowFromFile(tmpl), workflow.ValidateOptions{KnownNodeType: known})
			for _, is := range rep.Issues {
				if is.Severity == "error" || is.Code != workflow.IssueNeedsSetup {
					t.Errorf("template %s %s [%s] node=%s field=%s: %s (hint: %s)", meta.ID, strings.ToUpper(is.Severity), is.Code, is.NodeID, is.Field, is.Message, is.Hint)
				}
			}
		}
	})

	t.Run("examples", func(t *testing.T) {
		examplesDir := filepath.Join("..", "..", "..", "examples")
		files, err := filepath.Glob(filepath.Join(examplesDir, "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, filepath.Join(examplesDir, "orgs", "content-team", "publish-post.json"))
		for _, f := range files {
			rel, _ := filepath.Rel(examplesDir, f)
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatalf("%s: %v", rel, err)
			}
			var wfFile workflow.WorkflowFile
			if err := json.Unmarshal(raw, &wfFile); err != nil {
				t.Errorf("example %s JSON parse error: %v", rel, err)
				continue
			}
			rep := workflow.ValidateWorkflow(workflowFromFile(wfFile), workflow.ValidateOptions{KnownNodeType: known})
			for _, is := range rep.Issues {
				if is.Severity == "error" || is.Code != workflow.IssueNeedsSetup {
					t.Errorf("example %s %s [%s] node=%s field=%s: %s (hint: %s)", rel, strings.ToUpper(is.Severity), is.Code, is.NodeID, is.Field, is.Message, is.Hint)
				}
			}
		}
	})
}

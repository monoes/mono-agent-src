package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

// TestREADMEWorkflowJSONValidates ensures every workflow JSON snippet in
// README.md parses and passes workflow validation with zero errors.
func TestREADMEWorkflowJSONValidates(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	re := regexp.MustCompile("(?s)```json\\s*\n(.*?)```")
	matches := re.FindAllStringSubmatch(string(raw), -1)
	reg := buildNodeRegistry(false, nil)

	checked := 0
	for i, m := range matches {
		body := m[1]
		if !strings.Contains(body, `"nodes"`) || !strings.Contains(body, `"connections"`) {
			continue
		}
		checked++
		wf, err := workflow.ParseWorkflowFileBytes([]byte(body))
		if err != nil {
			t.Fatalf("README.md JSON block #%d failed to parse: %v", i+1, err)
		}
		rep := workflow.ValidateWorkflow(&wf, workflow.ValidateOptions{KnownNodeType: reg.Has})
		for _, e := range rep.Errors {
			t.Errorf("README.md workflow JSON block #%d validation error: %s", i+1, e)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one workflow JSON block in README.md")
	}
}

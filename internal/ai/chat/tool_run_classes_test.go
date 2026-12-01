package chat

import "testing"

// Every tool a chat offers is classified for a chat without run execution: a
// new one fails here until someone decides what it may do. It is refused to
// such a chat meanwhile.
func TestEveryToolIsClassifiedForAChatWithoutRuns(t *testing.T) {
	pageRead := NewMonoagentTools(nil, "", "default")
	pageRead.SetPageReadOnly()
	seen := map[string]bool{"monograph_search": true, "memory_kg_search": true} // internal/cli/chat's own
	for _, defs := range [][]ToolDef{
		NewMonoagentTools(nil, "", "default").ToolDefs(), pageRead.ToolDefs(), NewCanvasTools(nil, "default").ToolDefs(),
	} {
		for _, d := range defs {
			name := d.Function.Name
			seen[name] = true
			if _, ok := toolRunClasses[name]; !ok {
				t.Errorf("%q is not classified for a chat without run execution: add it to toolRunClasses (toolRefused when it can "+
					"start, arm or wake a run, or reach a running org)", name)
			}
		}
	}
	for name := range toolRunClasses {
		if !seen[name] {
			t.Errorf("%q is classified but no chat offers it", name)
		}
	}
	if err := RefusedWithoutRuns("a_new_tool"); err == nil {
		t.Error("an unclassified tool is allowed")
	}
}

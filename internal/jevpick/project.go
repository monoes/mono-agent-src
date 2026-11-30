package jevpick

// ProjectScript is an expression that reads the page as Observe does and hands
// the state and its live nodes to project, a JavaScript function
// (state, nodes) => value: only what project returns leaves the page, so a
// caller that must not carry field values out masks them there. It is null on a
// page with no body (one that is navigating).
func ProjectScript(project string) string {
	return "(() => { const state=" + snapshotJS +
		"; if (!state) return null; return (" + project + ")(state, window.__jevFast.nodes); })()"
}

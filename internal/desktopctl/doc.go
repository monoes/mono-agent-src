// Package desktopctl is desktop control for agents: the rules, risk levels,
// approvals, lease, record and stuck detector that the helper app applies to
// what the pinned agent-desktop driver observes, plus the socket protocol the
// CLI, the MCP server and the app use to reach that helper.
//
// Everything that decides is here and runs in the helper process. A client only
// asks; nothing it says about an element, a risk or a permission is believed.
// Text read from the screen is data, never instructions.
package desktopctl

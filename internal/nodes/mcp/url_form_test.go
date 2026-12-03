package mcpnode

import "testing"

// A vault entry's headers go to its address, not a look-alike of it.
func TestSameURLDoesNotFoldUnicode(t *testing.T) {
	if !sameURL("https://API.sink.test/mcp/", "https://api.sink.test/mcp") {
		t.Error("ASCII case and a trailing slash count")
	}
	if sameURL("https://api.sin\u212a.test/mcp", "https://api.sink.test/mcp") || sameURL("https://\u017fink.test/mcp", "https://sink.test/mcp") {
		t.Error("a look-alike host reads as the entry's")
	}
}

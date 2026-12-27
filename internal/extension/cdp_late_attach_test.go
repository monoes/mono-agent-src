package extension

import "testing"

func TestCdpClientRememberTabAfterCloseReturnsFalse(t *testing.T) {
	c := newCdpClient(nil)
	if !c.rememberTab(42) {
		t.Fatal("expected rememberTab(42) to succeed before close")
	}
	tabs := c.closeAndDrainTabs()
	if len(tabs) != 1 || tabs[0] != 42 {
		t.Fatalf("expected drained tabs [42], got %v", tabs)
	}
	if c.rememberTab(99) {
		t.Fatal("expected rememberTab(99) to return false after closeAndDrainTabs")
	}
	if got := c.attachedTabs(); len(got) != 0 {
		t.Fatalf("expected no tabs recorded after close, got %v", got)
	}
}

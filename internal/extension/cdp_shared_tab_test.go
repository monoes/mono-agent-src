package extension

import (
	"encoding/json"
	"testing"
)

// gap-chrome-lifecycle-4: when two CDP relay clients share a tab on the same
// browser instance, the first to leave must not detach the debugger under the
// second; only the last client triggers cdp_detach. If the tab is detached
// anyway, remaining clients receive an Inspector.detached event.
func TestCdpSharedTabRefCountAndDetachedNotification(t *testing.T) {
	srv := &Server{}
	c1 := newCdpClient(nil)
	c1.target = Target{Instance: "inst-1"}
	c2 := newCdpClient(nil)
	c2.target = Target{Instance: "inst-1"}
	cOtherBrowser := newCdpClient(nil)
	cOtherBrowser.target = Target{Instance: "inst-2"}

	srv.addCdpClient(c1)
	srv.addCdpClient(c2)
	srv.addCdpClient(cOtherBrowser)

	c1.rememberTab(7)
	c2.rememberTab(7)
	cOtherBrowser.rememberTab(7)

	// While c2 still holds tab 7 on inst-1, c1 leaving must see another holder.
	if !srv.otherCdpClientHoldsTab(c1, "inst-1", 7) {
		t.Fatal("expected otherCdpClientHoldsTab to report true while c2 holds tab 7")
	}

	// Once c2 forgets tab 7, cOtherBrowser on inst-2 must NOT count as holding inst-1's tab 7.
	c2.forgetTab(7)
	if srv.otherCdpClientHoldsTab(c1, "inst-1", 7) {
		t.Fatal("expected otherCdpClientHoldsTab to ignore client on another browser instance")
	}

	// Re-attach c2 and verify notifyTabDetached delivers Inspector.detached to c2 only.
	c2.rememberTab(7)
	srv.notifyTabDetached(c1, "inst-1", 7, "detached_by_other_client")

	if c2.hasTab(7) {
		t.Fatal("expected c2 to forget tab 7 after notifyTabDetached")
	}
	select {
	case frame := <-c2.events:
		var env struct {
			Type string `json:"type"`
			Data struct {
				TabID  int               `json:"tabId"`
				Method string            `json:"method"`
				Params map[string]string `json:"params"`
			} `json:"data"`
		}
		if err := json.Unmarshal(frame, &env); err != nil {
			t.Fatalf("unmarshal event frame: %v", err)
		}
		if env.Type != CdpEventType || env.Data.TabID != 7 || env.Data.Method != "Inspector.detached" {
			t.Fatalf("unexpected detached event: %+v", env)
		}
	default:
		t.Fatal("expected Inspector.detached event to be queued for remaining client c2")
	}

	// cOtherBrowser on inst-2 must not have received inst-1's detach event.
	select {
	case frame := <-cOtherBrowser.events:
		t.Fatalf("unexpected event for other browser instance: %s", string(frame))
	default:
	}
}

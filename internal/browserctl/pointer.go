package browserctl

import (
	"errors"
	"fmt"
	"time"

	"github.com/monoes/mono-agent/internal/extension"
)

// browser hover · back · forward.

var hoverJS = "/*mono:hover*/(() => {" + formLibJS + maskJS + `
  const A = __MONO_ARGS__;
  const refused = refusal(A.selector);
  if (refused) return { badSelector: refused };
  let el = document.querySelector(A.selector);
  if (el && insideSecret(el)) el = null;
  if (!el || !shown(el)) return { found: false, hidden: !!el };
  el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
  const r = el.getBoundingClientRect();
  const x = Math.round(r.left + r.width / 2), y = Math.round(r.top + r.height / 2);
  const top = document.elementFromPoint(x, y);
  return { found: true, x, y, covered: !top || !(el === top || el.contains(top)) };
})()`

// Hover moves the real mouse pointer over the element selector matches, so
// what a page shows on hover (a menu, a tooltip) appears. Nothing is pressed.
func (s *Session) Hover(selector string) error {
	var at struct {
		Found, Hidden, Covered bool
		X, Y                   int
		BadSelector            string `json:"badSelector"`
	}
	if err := s.runPageJS(hoverJS, map[string]any{"selector": selector}, &at); err != nil {
		return err
	}
	switch {
	case at.BadSelector != "":
		return &BadSelectorError{Reason: clean(at.BadSelector, 300)}
	case !at.Found:
		return &NoMatchError{Selector: selector, Hidden: at.Hidden}
	case at.Covered:
		return fmt.Errorf("another element covers %s, so the pointer would not be over it", selector)
	}
	_, err := s.Page().CDP("Input.dispatchMouseEvent", map[string]interface{}{"type": "mouseMoved", "x": at.X, "y": at.Y, "button": "none"})
	return err
}

// ErrNoHistory is a back or forward with no page to go to.
var ErrNoHistory = errors.New("there is no page to go to in that direction")

// historySettle gives a history navigation time to begin before its load is
// waited for.
const historySettle = 300 * time.Millisecond

// History goes one step back (delta -1) or forward (1) in the tab's history
// and returns the address it ended on. The page it would go to is checked like
// one navigated to, before and after.
func (s *Session) History(delta int) (string, error) {
	res, err := s.Page().CDP("Page.getNavigationHistory", nil)
	if err != nil {
		return "", err
	}
	current, _ := number(res["currentIndex"])
	entries, _ := res["entries"].([]interface{})
	at := current + delta
	if at < 0 || at >= len(entries) {
		return "", ErrNoHistory
	}
	entry, _ := entries[at].(map[string]interface{})
	target, _ := entry["url"].(string)
	id, ok := number(entry["id"])
	if !ok || blank(target) {
		return "", ErrNoHistory
	}
	if err := s.check(target); err != nil {
		return "", err
	}
	s.markLoad()
	if _, err := s.Page().CDP("Page.navigateToHistoryEntry", map[string]interface{}{"entryId": id}); err != nil {
		return "", err
	}
	// The command returns before the tab starts loading.
	time.Sleep(historySettle)
	tab := s.tabID
	// The wait is for the new page, so it names no expected origin.
	_, _ = s.sendRaw(tab, extension.CmdWaitLoad, map[string]interface{}{"timeout": loadTimeout.Milliseconds()}, loadTimeout+5*time.Second)
	if err := s.UseTab(tab); err != nil {
		if s.policy.Agent {
			s.dropRefused(tab)
		}
		return "", err
	}
	return s.url, nil
}

func number(v interface{}) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	}
	return 0, false
}

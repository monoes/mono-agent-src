package extension

import (
	"fmt"
	"time"

	"github.com/go-rod/rod/lib/proto"

	"github.com/monoes/mono-agent/internal/browser"
)

const defaultTimeout = 30 * time.Second

// commandSender abstracts where a Command actually gets dispatched to the
// Chrome extension: either a *Server holding the live WebSocket connection
// directly, or a *RemoteSender relaying through another local process's
// Server over HTTP. This lets ExtensionPage/ExtensionElement work identically
// whether this process owns the extension connection or not.
type commandSender interface {
	SendCommand(cmd *Command, timeout time.Duration) (*Response, error)
}

// ExtensionPage implements browser.PageInterface by sending commands to the
// Chrome Extension, either directly (via *Server) or relayed through another
// process that owns the extension connection (via *RemoteSender).
type ExtensionPage struct {
	server  commandSender
	tabID   int
	timeout time.Duration
}

// Compile-time check that ExtensionPage satisfies browser.PageInterface.
var _ browser.PageInterface = (*ExtensionPage)(nil)

// NewExtensionPage creates a page handle for the given tab.
func NewExtensionPage(server commandSender, tabID int) *ExtensionPage {
	return &ExtensionPage{
		server:  server,
		tabID:   tabID,
		timeout: defaultTimeout,
	}
}

func (ep *ExtensionPage) effectiveTimeout() time.Duration {
	if ep.timeout > 0 {
		return ep.timeout
	}
	return defaultTimeout
}

// dataMap safely extracts the Data field as a map.
func (r *Response) dataMap() map[string]interface{} {
	if m, ok := r.Data.(map[string]interface{}); ok {
		return m
	}
	return nil
}

func (ep *ExtensionPage) send(cmdType string, params map[string]interface{}) (*Response, error) {
	if params == nil {
		params = make(map[string]interface{})
	}
	return ep.server.SendCommand(&Command{
		Type:   cmdType,
		TabID:  ep.tabID,
		Params: params,
	}, ep.effectiveTimeout())
}

// ---------------------------------------------------------------------------
// Navigation
// ---------------------------------------------------------------------------

func (ep *ExtensionPage) Navigate(url string) error {
	_, err := ep.send(CmdNavigate, map[string]interface{}{
		"url":     url,
		"timeout": ep.effectiveTimeout().Milliseconds(),
	})
	return err
}

func (ep *ExtensionPage) WaitLoad() error {
	_, err := ep.send(CmdWaitLoad, nil)
	return err
}

func (ep *ExtensionPage) WaitDOMStable(timeout time.Duration) error {
	_, err := ep.send(CmdWaitLoad, map[string]interface{}{
		"timeout": timeout.Milliseconds(),
		"mode":    "dom_stable",
	})
	return err
}

func (ep *ExtensionPage) WaitIdle(timeout time.Duration) error {
	_, err := ep.send(CmdWaitLoad, map[string]interface{}{
		"timeout": timeout.Milliseconds(),
		"mode":    "idle",
	})
	return err
}

func (ep *ExtensionPage) Reload() error {
	_, err := ep.send(CmdReload, map[string]interface{}{
		"timeout": ep.effectiveTimeout().Milliseconds(),
	})
	return err
}

func (ep *ExtensionPage) GetURL() (string, error) {
	resp, err := ep.send(CmdPageInfo, nil)
	if err != nil {
		return "", err
	}
	url, _ := resp.dataMap()["url"].(string)
	return url, nil
}

// ---------------------------------------------------------------------------
// Element queries
// ---------------------------------------------------------------------------

func (ep *ExtensionPage) Element(selector string, timeout time.Duration) (browser.ElementHandle, error) {
	resp, err := ep.server.SendCommand(&Command{
		Type:  CmdElement,
		TabID: ep.tabID,
		Params: map[string]interface{}{
			"selector": selector,
			"timeout":  timeout.Milliseconds(),
		},
	}, timeout+5*time.Second)
	if err != nil {
		return nil, err
	}
	elemID, _ := resp.dataMap()["elementId"].(string)
	if elemID == "" {
		return nil, fmt.Errorf("element not found: %s", selector)
	}
	return &ExtensionElement{server: ep.server, tabID: ep.tabID, elementID: elemID, timeout: ep.effectiveTimeout()}, nil
}

func (ep *ExtensionPage) ElementX(xpath string, timeout time.Duration) (browser.ElementHandle, error) {
	resp, err := ep.server.SendCommand(&Command{
		Type:  CmdElement,
		TabID: ep.tabID,
		Params: map[string]interface{}{
			"xpath":   xpath,
			"timeout": timeout.Milliseconds(),
		},
	}, timeout+5*time.Second)
	if err != nil {
		return nil, err
	}
	elemID, _ := resp.dataMap()["elementId"].(string)
	if elemID == "" {
		return nil, fmt.Errorf("element not found: %s", xpath)
	}
	return &ExtensionElement{server: ep.server, tabID: ep.tabID, elementID: elemID, timeout: ep.effectiveTimeout()}, nil
}

func (ep *ExtensionPage) Elements(selector string) ([]browser.ElementHandle, error) {
	resp, err := ep.send(CmdElements, map[string]interface{}{"selector": selector})
	if err != nil {
		return nil, err
	}
	ids, ok := resp.dataMap()["elementIds"].([]interface{})
	if !ok {
		return nil, nil
	}
	elems := make([]browser.ElementHandle, 0, len(ids))
	for _, raw := range ids {
		if id, ok := raw.(string); ok {
			elems = append(elems, &ExtensionElement{
				server: ep.server, tabID: ep.tabID, elementID: id, timeout: ep.effectiveTimeout(),
			})
		}
	}
	return elems, nil
}

func (ep *ExtensionPage) Has(selector string) (bool, error) {
	resp, err := ep.send(CmdHas, map[string]interface{}{"selector": selector})
	if err != nil {
		return false, err
	}
	// content.js answers {exists: bool}; "found" is accepted for older
	// extension builds.
	m := resp.dataMap()
	if exists, ok := m["exists"].(bool); ok {
		return exists, nil
	}
	found, _ := m["found"].(bool)
	return found, nil
}

func (ep *ExtensionPage) Race(selectors []string, timeout time.Duration) (int, browser.ElementHandle, error) {
	resp, err := ep.server.SendCommand(&Command{
		Type:  CmdRace,
		TabID: ep.tabID,
		Params: map[string]interface{}{
			"selectors": selectors,
			"timeout":   timeout.Milliseconds(),
		},
	}, timeout+5*time.Second)
	if err != nil {
		return -1, nil, err
	}
	idx, _ := resp.dataMap()["index"].(float64)
	elemID, _ := resp.dataMap()["elementId"].(string)
	if elemID == "" {
		return int(idx), nil, nil
	}
	elem := &ExtensionElement{server: ep.server, tabID: ep.tabID, elementID: elemID, timeout: ep.effectiveTimeout()}
	return int(idx), elem, nil
}

// ---------------------------------------------------------------------------
// Keyboard / input
// ---------------------------------------------------------------------------

func (ep *ExtensionPage) KeyboardType(keys ...rune) error {
	_, err := ep.send(CmdKeyboardType, map[string]interface{}{
		"text": string(keys),
	})
	return err
}

func (ep *ExtensionPage) KeyboardPress(key rune) error {
	_, err := ep.send(CmdKeyboardPress, map[string]interface{}{
		"key": string(key),
	})
	return err
}

// EvalCDP evaluates JavaScript via chrome.debugger Runtime.evaluate (bypasses CSP).
func (ep *ExtensionPage) EvalCDP(js string) (interface{}, error) {
	resp, err := ep.send("eval_cdp", map[string]interface{}{
		"expression": js,
	})
	if err != nil {
		return nil, err
	}
	data := resp.Data
	if m := resp.dataMap(); m != nil {
		if r, ok := m["result"]; ok {
			data = r
		}
	}
	return data, nil
}

// CDP sends one raw Chrome DevTools Protocol command to this tab through the
// extension's chrome.debugger relay (cdp_proxy.js) and returns its result.
// The extension refuses it on about:blank — navigate first.
func (ep *ExtensionPage) CDP(method string, params map[string]interface{}) (map[string]interface{}, error) {
	if params == nil {
		params = map[string]interface{}{}
	}
	resp, err := ep.server.SendCommand(&Command{
		Type:   CmdCdp,
		TabID:  ep.tabID,
		Params: map[string]interface{}{"method": method, "params": params},
	}, cdpCommandTimeout)
	if err != nil {
		return nil, fmt.Errorf("cdp %s: %w", method, err)
	}
	result, _ := resp.dataMap()["result"].(map[string]interface{})
	if result == nil {
		result = map[string]interface{}{}
	}
	return result, nil
}

// TypeCDP types text using Chrome Debugger Protocol (Input.insertText).
// Optionally clicks the element via CDP first for real focus.
func (ep *ExtensionPage) TypeCDP(text string) error {
	_, err := ep.send("type_cdp", map[string]interface{}{
		"text": text,
	})
	return err
}

// TypeCDPOnElement types text via CDP after clicking the element for real focus.
func (ep *ExtensionPage) TypeCDPOnElement(text string, elementID string) error {
	_, err := ep.send("type_cdp", map[string]interface{}{
		"text":      text,
		"elementId": elementID,
	})
	return err
}

// InsertTextOnElement sends text to a specific element by ID.
func (ep *ExtensionPage) InsertTextOnElement(text string, elementID string) error {
	_, err := ep.send(CmdInsertText, map[string]interface{}{
		"text":      text,
		"elementId": elementID,
	})
	return err
}

func (ep *ExtensionPage) InsertText(text string) error {
	_, err := ep.send(CmdInsertText, map[string]interface{}{
		"text": text,
	})
	return err
}

// ---------------------------------------------------------------------------
// Mouse
// ---------------------------------------------------------------------------

func (ep *ExtensionPage) MouseScroll(x, y float64, steps int) error {
	_, err := ep.send(CmdScroll, map[string]interface{}{
		"x": x, "y": y, "steps": steps,
	})
	return err
}

// ---------------------------------------------------------------------------
// Eval
// ---------------------------------------------------------------------------

// Eval runs js in the tab's main world through chrome.scripting, which is
// subject to the page's CSP. A failure — CSP refusing eval, a thrown
// exception, a timeout, a lost connection — is returned as an error carrying
// the extension's message. The result is still a non-nil (empty) EvalResult,
// so callers that deliberately ignore the error can keep calling its
// accessors. Use EvalCDP when the page CSP must be bypassed.
func (ep *ExtensionPage) Eval(js string, args ...interface{}) (*browser.EvalResult, error) {
	resp, err := ep.send(CmdEval, map[string]interface{}{
		"expression": js,
		"args":       args,
	})
	if err != nil {
		return browser.NewEvalResult(nil), err
	}
	data := resp.Data
	if m := resp.dataMap(); m != nil {
		if r, ok := m["result"]; ok {
			data = r
		}
	}
	return browser.NewEvalResult(data), nil
}

// QueryCount counts elements matching a CSS selector via the content script.
func (ep *ExtensionPage) QueryCount(selector string) (int, error) {
	resp, err := ep.send("query_count", map[string]interface{}{
		"selector": selector,
	})
	if err != nil {
		return 0, err
	}
	if m := resp.dataMap(); m != nil {
		if r, ok := m["result"].(float64); ok {
			return int(r), nil
		}
	}
	return 0, nil
}

// QueryText gets text content of the last element matching a CSS selector.
func (ep *ExtensionPage) QueryText(selector string) (string, error) {
	resp, err := ep.send("query_text", map[string]interface{}{
		"selector": selector,
	})
	if err != nil {
		return "", err
	}
	if m := resp.dataMap(); m != nil {
		if r, ok := m["result"].(string); ok {
			return r, nil
		}
	}
	return "", nil
}

// FetchImageBase64 extracts images matching the selector via the content script.
func (ep *ExtensionPage) FetchImageBase64(selector string) ([]map[string]interface{}, error) {
	resp, err := ep.send("fetch_image_base64", map[string]interface{}{
		"selector": selector,
	})
	if err != nil {
		return nil, err
	}
	if m := resp.dataMap(); m != nil {
		if arr, ok := m["result"].([]interface{}); ok {
			var results []map[string]interface{}
			for _, item := range arr {
				if im, ok := item.(map[string]interface{}); ok {
					results = append(results, im)
				}
			}
			return results, nil
		}
	}
	return nil, fmt.Errorf("no images found")
}

// ---------------------------------------------------------------------------
// Cookies
// ---------------------------------------------------------------------------

// SetCookies injects session cookies into the extension-connected tab via
// chrome.cookies.set. Expects []*proto.NetworkCookieParam, matching the
// RodPage implementation so callers (e.g. cliSessionProvider) can treat both
// backends uniformly.
func (ep *ExtensionPage) SetCookies(cookies interface{}) error {
	params, ok := cookies.([]*proto.NetworkCookieParam)
	if !ok {
		return fmt.Errorf("SetCookies: expected []*proto.NetworkCookieParam, got %T", cookies)
	}
	if len(params) == 0 {
		return nil
	}

	payload := make([]map[string]interface{}, 0, len(params))
	for _, c := range params {
		cookie := map[string]interface{}{
			"name":     c.Name,
			"value":    c.Value,
			"domain":   c.Domain,
			"path":     c.Path,
			"secure":   c.Secure,
			"httpOnly": c.HTTPOnly,
		}
		if c.SameSite != "" {
			cookie["sameSite"] = string(c.SameSite)
		}
		if c.Expires > 0 {
			cookie["expires"] = float64(c.Expires)
		}
		payload = append(payload, cookie)
	}

	resp, err := ep.send("set_cookies", map[string]interface{}{"cookies": payload})
	if err != nil {
		return fmt.Errorf("set_cookies: %w", err)
	}
	if m := resp.dataMap(); m != nil {
		if failed, ok := m["failed"].(float64); ok && failed > 0 {
			if set, ok := m["set"].(float64); !ok || set == 0 {
				return fmt.Errorf("set_cookies: all %d cookie(s) failed", int(failed))
			}
		}
	}
	return nil
}

// GetCookies returns the extension-connected tab's current cookies for its URL.
func (ep *ExtensionPage) GetCookies() (interface{}, error) {
	resp, err := ep.send("get_cookies", nil)
	if err != nil {
		return nil, fmt.Errorf("get_cookies: %w", err)
	}
	if m := resp.dataMap(); m != nil {
		return m["cookies"], nil
	}
	return nil, nil
}

// ---------------------------------------------------------------------------
// Timeout
// ---------------------------------------------------------------------------

// Timeout returns a new ExtensionPage whose operations are bounded by d.
func (ep *ExtensionPage) Timeout(d time.Duration) browser.PageInterface {
	return &ExtensionPage{
		server:  ep.server,
		tabID:   ep.tabID,
		timeout: d,
	}
}

// ---------------------------------------------------------------------------
// Close
// ---------------------------------------------------------------------------

// Close closes this tab in the real Chrome browser.
func (ep *ExtensionPage) Close() error {
	_, err := ep.send(CmdCloseTab, nil)
	return err
}

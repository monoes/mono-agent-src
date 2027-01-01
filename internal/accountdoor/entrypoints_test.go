package accountdoor

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// doors is the inventory of every place the daemon accepts a connection or
// registers a route (account gate B3b, Task 9, issue #368), with what guards it.
// A new site fails TestEveryEntryPointIsAccountedFor until it is added here, which
// is the moment to ask whether a locked account can reach work through it.
var doors = map[string]string{
	"internal/account/oauth.go":                "the sign-in redirect catcher: open by design, it is how a login lands",
	"internal/cli/apiruntime/runtime.go":       "dedicated /v1 listener: Gateway.Serve, every route behind Gateway.auth",
	"internal/cli/daemon/daemon.go":            "HTTP API listener: httpapi.Server.Serve behind accountGate",
	"internal/cli/httpapicli/httpapi.go":       "HTTP API listener: httpapi.Server.ListenAndServe behind accountGate",
	"internal/connections/oauth.go":            "a connection's OAuth redirect catcher, started by a gated command or by the app; stores a token, starts no work",
	"internal/connections/oauth1_flow.go":      "a connection's OAuth 1.0a redirect catcher, started by a gated command or by the app; stores a token, starts no work",
	"internal/desktopctl/server.go":            "the desktop helper's unix socket: 0600, peers of the user's uid only. The helper knows no account; every desktop command and desktop_* tool that monoagent offers is refused signed out (TestDesktopDoorsAreGated). A process of the user that speaks to the socket itself gets desktop control under the helper's own rules and dialogs, and reaches no workflow, gated command or account use",
	"internal/doomsday/stop/emergency.go":      "the open-ended mode's emergency socket: a 0600 unix socket in the run's private directory, peers of the host's uid only (TestEmergencyWrongPeerUIDRefused), one STOP line with the per-run MAC (TestEmergencyChannel); the only thing it does is close the dispatch barrier, so a locked account gains no work through it, and a refused stop is never needed because a stop is always allowed",
	"internal/doomsday/stop/host_probe.go":     "the start-time self-test's transient listener (peerSelfTest): a unix socket named .sNNN made in the run's directory for the length of one probe, accepting the probe's own single connection from this process to check that the peer is identified as this user; it never reads or writes on it (TestPeerSelfTestListenerServesNothingAndIsGoneAfterwards: a second client's request gets no answer and the socket is gone afterwards), serves no request, runs no work and is no network listener. It exists only while stop.ProbeAt runs, and that is called only from the verbs the account gate refuses signed out (render, start, finish and per verification unit) and from StoreEngine.Enter; stop, the one verb that works signed out, never probes: TestNoDoomsdayVerbRunsTheSelfTestsSignedOutAndRenderDoesSignedIn",
	"internal/doomsday/stop/anchor_service.go": "the macOS host's anchor socket: a 0600 unix socket in the run's private directory, peers of the operator's uid only (TestAnchorServiceRefusesAPeerThatIsNotTheOperatorAndStartsNothing), one ANCHOR line naming a run unit (TestAnchorServiceRefusesAnythingButAUnitNameAndStartsNothing); the only thing it starts is an idle blocking /bin/sleep under that name, no workflow, command or account use, so a locked account gains no work through it; it is served by the coder host from every macOS host start (not only while the mode runs), which is harmless: at most 16 idle anchors, none unless asked, and the verb that asks it (start) is refused signed out",
	"internal/extension/cdp.go":                "/monoagent/cdp upgrade: token, then account (upgrade and each command)",
	"internal/extension/server.go":             "bridge: /monoagent/* routes and the extension socket; see TestTheOpenEndpointsOfALockedBridge",
	"internal/extension/server_auth.go":        "bridge: the extension socket's upgrade (handleWS, split out of server.go), token first; see TestTheOpenEndpointsOfALockedBridge",
	"internal/httpapi/server.go":               "HTTP API routes: auth wrapper plus accountGate",
	"internal/openaiapi/register.go":           "/v1 routes, each behind Gateway.auth",
	"internal/openaiapi/serve.go":              "dedicated /v1 listener and its /health",
	"internal/procbind/sockdir.go":             "the binding service's unix socket: a 0700 directory of the user, peers of that uid only, and it answers whether a caller may use a bound token; it runs no workflow, calls no gated command and uses no account, so a locked account gains nothing through it; nothing starts it yet",
	"internal/procbind/sockdir_windows.go":     "the Windows binding service's unix socket (and Ready's one-shot self-connect probe in a temp directory): a directory of the user with a protected access list, peers of that user only (the peer's process token is read), and it answers whether a caller may use a bound token; it runs no workflow, calls no gated command and uses no account, so a locked account gains nothing through it; nothing starts it unless the binding setting is on",
	"internal/orgbridge/receiver.go":           "POST /org-endpoint/{id}: Receiver.ServeHTTP gate first",
	"internal/vmbox/box.go":                    "the desktop VM's egress proxy: listens on the VM network's gateway only, serves only that subnet and the domains the user listed; it lives as long as `desktop vm up`, which is refused signed out (TestDesktopDoorsAreGated), and runs no work",
	"internal/vmbox/vnc.go":                    "the desktop VM's loopback VNC tunnel with a per-run password, carried to the VM only; it lives as long as `desktop vm watch|take`, which are refused signed out (TestDesktopDoorsAreGated), and runs no work",
	"internal/workflow/webhook_server.go":      "webhook listener: WebhookServer.ServeHTTP gate first",
}

func TestEveryEntryPointIsAccountedFor(t *testing.T) {
	root := filepath.Join("..", "..")
	skipDir := map[string]bool{"wails-app": true, ".git": true, ".claude": true, "node_modules": true, "chrome-extension": true, "docs": true}
	found := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return nil // a file this build does not compile is no door
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			recv, _ := sel.X.(*ast.Ident)
			switch sel.Sel.Name {
			case "ListenAndServe", "ListenAndServeTLS", "ListenUnix", "ListenPacket", "Upgrade":
			case "Listen":
				if recv == nil || recv.Name != "net" {
					return true
				}
			case "Handle", "HandleFunc":
				if recv == nil || (recv.Name != "mux" && recv.Name != "http") {
					return true
				}
			default:
				return true
			}
			rel, _ := filepath.Rel(root, path)
			found[filepath.ToSlash(rel)] = true
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var unknown, stale []string
	for file := range found {
		if _, ok := doors[file]; !ok {
			unknown = append(unknown, file)
		}
	}
	for file := range doors {
		if !found[file] {
			stale = append(stale, file)
		}
	}
	sort.Strings(unknown)
	sort.Strings(stale)
	if len(unknown) > 0 {
		t.Errorf("these files accept connections or register routes and are not in the doors inventory: %v\nDecide what stops a locked account at each, add its test, then list it.", unknown)
	}
	if len(stale) > 0 {
		t.Errorf("the doors inventory lists files that no longer have an entry point: %v", stale)
	}
}

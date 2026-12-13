package connections_test

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

const connectionsPath = "github.com/monoes/mono-agent/internal/connections"

// reviewedCredentialUses are the functions outside this package that take hold
// of a saved connection's credential: they load a Connection, read its Data,
// or call a function that hands the data on. Each says what keeps the
// credential at the connection's own service, or why it is never sent.
//
// A new function fails the test below until it is listed. Before listing one
// that sends the data anywhere, hold the destination: a node's step goes
// through workflow.CheckCredentialDestinations (hosts, and the platform of a
// step nobody approved); anything else asks Connection.CheckPlatform (or
// connections.Serves) before it builds a request.
var reviewedCredentialUses = map[string]string{
	"cmd/monoagentcli/node.go resolveCredentialData":                                      "the loader of `node run` and `people messages compose`, which both hold the platform",
	"internal/cli/connect/connect.go Deps.getScopedConnection":                            "loader of the connect commands",
	"internal/cli/connect/connect.go Deps.newConnectListCmd":                              "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/connect/connect.go Deps.newConnectRefreshCmd":                           "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/cli/connect/connect.go Deps.newConnectRemoveCmd":                            "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/connect/connect.go Deps.newConnectTestCmd":                              "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/cli/connect/connect.go Deps.runConnectPlatform":                             "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/cli/connect/direct.go Deps.newConnectForNodeCmd":                            "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/connect/direct.go Deps.newConnectOAuthCmd":                              "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/cli/connect/direct.go Deps.newConnectSaveCmd":                               "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/cli/connect/direct.go connectionsForNode":                                   "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/connect/for_agents.go ForNode":                                          "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/connect/resources.go Deps.withResourceCredential":                       "Connection.CheckPlatform before any request",
	"internal/cli/connect/resources.go tokenExpiresSoon":                                  "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/daemon/queue_triggers.go *queueTriggerSource.Activate":                  "ResolveTriggerCredentials holds hosts and platform",
	"internal/cli/doctor/env_accounts.go ConnectionSecrets":                               "the values to scrub from errors",
	"internal/cli/doctor/env_accounts.go addAccountHooks":                                 "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/cli/doctor/env_accounts.go tokenExpired":                                    "sends nothing: listed, redacted or kept on this machine",
	"internal/cli/node/run.go Deps.newNodeRunCmd":                                         "a step's merge: CheckCredentialDestinations judges the resolved config before it runs (workflow.ResolveStep)",
	"internal/cli/people/messages_compose.go Deps.runOutlookNode":                         "Connection.CheckPlatform(outlook) before the credential is resolved",
	"internal/cli/people/import_gmail.go Deps.newPeopleImportGmailCmd":                    "Connection.CheckPlatform(gmail) on the pinned connection before that same one is resolved; the token goes to Gmail only",
	"internal/cli/secret/export.go rematerializeConnection":                               "sends nothing: listed, redacted or kept on this machine",
	"internal/evaluation/dataset.go Dataset.sheetRows":                                    "connections.Serves(google_sheets) before the sheet is read",
	"internal/hilsend/gate.go prepare":                                                    "sends nothing: listed, redacted or kept on this machine",
	"internal/hilsend/sole.go ownServer":                                                  "compares hosts for an approval card",
	"internal/hilsend/sole.go samePort":                                                   "compares ports for an approval card",
	"internal/hilsend/sole.go savedConnection":                                            "loader of the approval card's host comparison",
	"internal/mcp/connection_check.go validateForProfile":                                 "sends nothing: listed, redacted or kept on this machine",
	"internal/mcp/connection_tools.go profileConnection":                                  "loader of the connection tools",
	"internal/mcp/connection_tools.go toolConnectionForNode":                              "sends nothing: listed, redacted or kept on this machine",
	"internal/mcp/connection_tools.go toolConnectionList":                                 "sends nothing: listed, redacted or kept on this machine",
	"internal/mcp/connection_tools.go toolConnectionResources":                            "Connection.CheckPlatform before any request",
	"internal/mcp/connection_tools.go toolConnectionTest":                                 "sends only to the connection's own platform (validate, refresh, connect)",
	"internal/mcp/node_run.go credentialData":                                             "loader of node_run",
	"internal/mcp/node_run.go resolveNodeCredential":                                      "a step's merge: CheckCredentialDestinations judges the resolved config before it runs",
	"internal/mcp/node_run.go toolNodeRun":                                                "a step's merge: CheckCredentialDestinations judges the resolved config before it runs (workflow.ResolveStep)",
	"internal/nodes/browser_adapter.go *BrowserNode.Execute":                              "reads the username that picks a browser session; no secret is sent",
	"internal/nodes/db/triggers.go *triggerSource.Activate":                               "its resolver is the daemon's ResolveTriggerCredentials",
	"internal/nodes/vector/credentials.go resolveNestedCredential":                        "CheckDestinationKeys, and CheckCredentialPlatform in a step nobody approved",
	"internal/nodes/vector/store.go *StoreNode.Execute":                                   "calls resolveNestedCredential",
	"internal/workflow/engine_webhook.go *WorkflowEngine.resolveCredential":               "the webhook registrars' resolver, used by TriggerManager.withCredential alone",
	"internal/workflow/execution_credential.go *WorkflowEngine.ResolveCredentials":        "its one caller, the evaluation dataset, holds the platform",
	"internal/workflow/execution_credential.go *WorkflowEngine.ResolveTriggerCredentials": "CheckDestinationKeys, and the platform for a definition nobody approved",
	"internal/workflow/execution_credential.go *WorkflowEngine.resolveCredentials":        "loader of the two above",
	"internal/workflow/execution_credential.go *runner.injectCredential":                  "a step's merge: CheckCredentialDestinations judges the resolved config before it runs",
	"internal/workflow/execution_credential.go mergeCredential":                           "a step's merge: CheckCredentialDestinations judges the resolved config before it runs",
	"internal/workflow/execution_node.go *runner.prepare":                                 "a step's merge: CheckCredentialDestinations judges the resolved config before it runs (checkCredentialUse)",
	"internal/workflow/execution_subnodes.go *runner.callTool":                            "a step's merge: CheckCredentialDestinations judges the resolved config before it runs (checkCredentialUse)",
	"internal/workflow/execution_subnodes.go *runner.resolveSubNodes":                     "a step's merge: CheckCredentialDestinations judges the resolved config before it runs (checkCredentialUse)",
	"internal/workflow/webhook_appactivate.go *TriggerManager.withCredential":             "every registrar call (register, check, renew, remove): registrarTakes for a definition nobody approved",
}

var credentialFunc = regexp.MustCompile(`(?i)^(resolve|merge|inject|load)\w*credential|^credentialData$`)

// Every function that takes hold of a saved connection's credential is one
// reviewedCredentialUses lists with its guard.
func TestEveryUseOfASavedCredentialIsReviewed(t *testing.T) {
	root := filepath.Join("..", "..")
	cmd := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Export,Dir,GoFiles,CgoFiles,Deps", "./...")
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	type pkg struct {
		ImportPath, Export, Dir string
		GoFiles, CgoFiles, Deps []string
	}
	var pkgs []pkg
	exports := map[string]string{}
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p pkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		pkgs = append(pkgs, p)
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	absRoot, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	checked := 0
	for _, p := range pkgs {
		if p.ImportPath == connectionsPath || !slices.Contains(p.Deps, connectionsPath) {
			continue
		}
		var files []*ast.File
		for _, name := range append(p.GoFiles, p.CgoFiles...) {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Types: map[ast.Expr]types.TypeAndValue{}}
		conf := types.Config{Importer: imp, FakeImportC: true}
		if _, err := conf.Check(p.ImportPath, fset, files, info); err != nil {
			t.Fatalf("type check %s: %v", p.ImportPath, err)
		}
		checked++
		for _, f := range files {
			for _, decl := range f.Decls {
				name := "(package)"
				if fd, ok := decl.(*ast.FuncDecl); ok {
					name = fd.Name.Name
					if fd.Recv != nil && len(fd.Recv.List) > 0 {
						name = types.ExprString(fd.Recv.List[0].Type) + "." + name
					}
				}
				file, _ := filepath.Rel(absRoot, fset.Position(decl.Pos()).Filename)
				key := filepath.ToSlash(file) + " " + name
				ast.Inspect(decl, func(n ast.Node) bool {
					if use := credentialUse(info, n); use != "" && !slices.Contains(found[key], use) {
						found[key] = append(found[key], use)
					}
					return true
				})
			}
		}
	}
	if checked < 20 {
		t.Fatalf("only %d packages checked: the scan is stale", checked)
	}
	var keys []string
	for k := range found {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if reviewedCredentialUses[k] == "" {
			t.Errorf("%s takes hold of a saved credential (%s) and is not reviewed: see reviewedCredentialUses", k, strings.Join(found[k], ", "))
		}
	}
	for k := range reviewedCredentialUses {
		if found[k] == nil {
			t.Errorf("reviewedCredentialUses lists %s, which takes hold of no credential: remove it", k)
		}
	}
}

// credentialUse says how n takes hold of a saved credential, or "".
func credentialUse(info *types.Info, n ast.Node) string {
	switch x := n.(type) {
	case *ast.SelectorExpr:
		sel := info.Selections[x]
		if sel != nil && sel.Kind() == types.FieldVal && x.Sel.Name == "Data" && isConnection(sel.Recv()) {
			return "reads Connection.Data"
		}
		if sel != nil && sel.Kind() == types.MethodVal && x.Sel.Name == "SecretValues" && isConnection(sel.Recv()) {
			return "calls Connection.SecretValues"
		}
	case *ast.CallExpr:
		result := info.Types[x].Type
		if result == nil {
			return ""
		}
		var callee string
		switch fun := ast.Unparen(x.Fun).(type) {
		case *ast.Ident:
			callee = fun.Name
		case *ast.SelectorExpr:
			callee = fun.Sel.Name
		}
		if returnsConnection(result) {
			return "loads with " + callee
		}
		if fun := info.Types[x.Fun].Type; fun != nil {
			if named, ok := fun.(*types.Named); ok && named.Obj().Name() == "CredentialResolver" {
				return "calls a CredentialResolver"
			}
		}
		if credentialFunc.MatchString(callee) {
			return "calls " + callee
		}
	}
	return ""
}

// isConnection is whether t is connections.Connection or a pointer to it.
func isConnection(t types.Type) bool {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	named, ok := t.(*types.Named)
	return ok && named.Obj().Name() == "Connection" && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == connectionsPath
}

func returnsConnection(t types.Type) bool {
	switch x := t.(type) {
	case *types.Tuple:
		for i := range x.Len() {
			if returnsConnection(x.At(i).Type()) {
				return true
			}
		}
		return false
	case *types.Slice:
		return isConnection(x.Elem())
	}
	return isConnection(t)
}

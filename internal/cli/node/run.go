package node

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/google/uuid"
	browserpkg "github.com/monoes/mono-agent/internal/browser"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/opgate"
	"github.com/monoes/mono-agent/internal/cli/revealgate"
	cfgpkg "github.com/monoes/mono-agent/internal/config"
	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/hilsend"
	"github.com/monoes/mono-agent/internal/logging"
	"github.com/monoes/mono-agent/internal/nodes"
	peoplenodes "github.com/monoes/mono-agent/internal/nodes/people"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/profiledir"
	"github.com/monoes/mono-agent/internal/publication"
	"github.com/monoes/mono-agent/internal/secrets"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
)

// newNodeRunCmd runs a single node type with provided config and input items.
func (d Deps) newNodeRunCmd() *cobra.Command {
	var (
		configJSON   string
		inputJSON    string
		outputFmt    string
		credentialID string
		stdinPayload bool
	)

	cmd := &cobra.Command{
		Use:   "run <node-type>",
		Short: "Execute a node type directly with given config and input",
		Long: `Execute any registered node type as a standalone operation.
Config and input items are passed as JSON. Results are printed to stdout.

Node types follow the pattern: category.name (e.g. http.request, comm.slack, control.if)

GEMINI NODES — NO API KEY REQUIRED:
  gemini.generate_text and gemini.generate_image use BROWSER AUTOMATION.
  monoagentcli opens gemini.google.com in a real Chrome session — no API key or billing needed.
  Setup: run 'monoagentcli login gemini' once to authenticate, then use the node directly.
  credential_id is optional — omit it and the saved session is resolved automatically.

  gemini.generate_image optional fields:
    referenceImagePath — local path to an image to upload BEFORE the prompt is sent.
                         Use this to ask Gemini to recreate the image in a different style.
                         If omitted, the node works as a normal text-to-image generation.
    maxWaitSeconds     — how long to wait for Gemini to finish generating (default: 120)
    downloadDir        — where to save generated images (default: ~/.monoagent/downloads)

Browser/social nodes (instagram, linkedin, gemini, etc.) require a saved session.
Run 'monoagentcli login <platform>' to create one.

The config resolves as it does for a node in a workflow: {{ }} expressions
($json is the first input item; $node[...] has no earlier outputs here),
@img-NNN references and @secret:<name> references. Run by an agent, the node is
a step the user has not approved: it reads a secret only under the profile's
agent access (monoagentcli secret agent-access).

Credentials are resolved automatically from stored connections when credential_id
is not provided in config. You can also pass --credential with a connection ID or
platform name to override. Token refresh is handled automatically for OAuth connections.`,
		Example: `  # HTTP GET request
  monoagentcli node run http.request --config '{"method":"GET","url":"https://httpbin.org/get"}'

  # Gemini text generation — NO API KEY, uses browser session
  # (run 'monoagentcli login gemini' first if you haven't already)
  monoagentcli node run gemini.generate_text --config '{"prompt":"Summarize AI news today"}'

  # Gemini image generation — NO API KEY, uses browser session, saves to disk
  monoagentcli node run gemini.generate_image \
    --config '{"prompt":"sunset over a mountain lake","downloadDir":"~/.monoagent/downloads"}'

  # Gemini image generation WITH a reference image (style transfer)
  # Upload a local image first; Gemini uses it as a reference and generates a similar image
  monoagentcli node run gemini.generate_image \
    --config '{"prompt":"recreate this in a watercolor painting style","referenceImagePath":"/path/to/photo.jpg","downloadDir":"~/.monoagent/downloads"}'

  # Hash a value with crypto node
  monoagentcli node run crypto --config '{"operation":"hash","algorithm":"sha256","value":"hello world"}'

  # Send a Slack message
  monoagentcli node run comm.slack --config '{"token":"xoxb-...","operation":"post_message","channel":"#general","message":"hello"}'

  # Run with input items from JSON
  monoagentcli node run core.set \
    --config '{"fields":{"status":"done"}}' \
    --input '[{"json":{"id":1,"name":"Alice"}}]'

  # Filter items
  monoagentcli node run core.filter \
    --config '{"condition":"{{eq $json.active true}}"}' \
    --input '[{"json":{"id":1,"active":true}},{"json":{"id":2,"active":false}}]'

  # Execute a shell command
  monoagentcli node run system.execute_command --config '{"command":"echo hello world"}'

  # Read an RSS feed
  monoagentcli node run system.rss_read --config '{"url":"https://hnrss.org/frontpage","limit":5}'

  # MySQL query (requires running DB)
  monoagentcli node run mysql --config '{"dsn":"user:pass@tcp(localhost:3306)/db","operation":"query","query":"SELECT 1 AS n"}'

  # Google Sheets (auto-resolves credential from stored connections)
  monoagentcli node run service.google_sheets --config '{"operation":"read_rows","spreadsheetId":"abc123","range":"Sheet1!A1:D10"}'

  # Explicit credential by connection ID or platform name
  monoagentcli node run service.google_sheets --credential google_sheets --config '{"operation":"read_rows","spreadsheetId":"abc123"}'

  # Outlook: list any mailbox folder, not just inbox — mailbox accepts any
  # well-known Graph folder name (inbox, drafts, sentitems, deleteditems,
  # junkemail, archive, outbox)
  monoagentcli node run service.outlook_mail --credential outlook --config '{"operation":"list_messages","mailbox":"drafts","max_results":10}'
  monoagentcli node run service.outlook_mail --credential outlook --config '{"operation":"list_messages","mailbox":"sentitems","max_results":10}'`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			nodeType := args[0]

			// The global --json asks for machine-readable output, as on
			// every other command; an explicit --output still wins.
			if d.JSONOutput != nil && d.JSONOutput() && !cmd.Flags().Changed("output") {
				outputFmt = "json"
			}
			switch outputFmt {
			case "pretty", "json", "jsonl":
			default:
				return d.InvalidInput("invalid --output format %q (expected pretty, json, or jsonl)", outputFmt)
			}

			// --stdin reads {"config":{...},"input":[...]} from stdin so secrets in
			// config (DB passwords, API keys) never appear in argv, which is
			// world-readable via ps / /proc/<pid>/cmdline.
			if stdinPayload {
				secrets.MarkStdinConsumed()
				raw, err := io.ReadAll(os.Stdin)
				if err != nil {
					return fmt.Errorf("reading --stdin payload: %w", err)
				}
				if len(bytes.TrimSpace(raw)) == 0 {
					return d.InvalidInput(`empty --stdin payload — expected JSON object like {"config":{...},"input":[...]}`)
				}
				var payload struct {
					Config json.RawMessage `json:"config"`
					Input  json.RawMessage `json:"input"`
				}
				if err := json.Unmarshal(raw, &payload); err != nil {
					return d.InvalidInput("invalid --stdin JSON payload: %v", err)
				}
				if len(payload.Config) > 0 {
					configJSON = string(payload.Config)
				}
				if len(payload.Input) > 0 {
					inputJSON = string(payload.Input)
				}
			}

			// Open DB so AI nodes are available for execution.
			var rawDB *sql.DB
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			rawDB = db.DB
			defer db.Close()
			registry := d.BuildRegistry(rawDB)
			factory, ok := registry.Get(nodeType)
			if !ok {
				if strings.HasPrefix(nodeType, "trigger.") {
					if _, isTrigger := workflow.ReadEmbeddedSchema(nodeType); isTrigger {
						return d.InvalidInput("trigger node %q cannot be run standalone — triggers are workflow entry points; create a workflow and run it with `monoagentcli workflow run <id>`", nodeType)
					}
				}
				if matches := closeTypeMatches(nodeType, registry.Types()); len(matches) > 0 {
					return d.NotFound("unknown node type %q. Did you mean one of: %s", nodeType, strings.Join(matches, ", "))
				}
				return d.NotFound("unknown node type %q. Run `monoagentcli node list` to see all types", nodeType)
			}

			// Parse config
			config := map[string]interface{}{}
			if configJSON != "" {
				if err := json.Unmarshal([]byte(configJSON), &config); err != nil {
					return d.InvalidInput("invalid --config JSON: %v", err)
				}
			}
			// Decided before anything is resolved: the saved connection below, the secret references in the
			// node (ctx, further down) and the destinations are all judged by this one answer.
			// callerWhy is the one verdict of this command on who runs it: "" for the user's own terminal,
			// else why not (a marked agent, the chat, a workflow, an agent token, a process inside a coder
			// turn that cleared its markers). Everything below that tells an agent's run from the user's
			// reads it; nothing asks again.
			callerWhy := opgate.RefusalFor("workflows")
			if nodeType == "vault.secret_get" {
				name, _ := config["name"].(string)
				allowed, err := secrets.CanAgentReveal(cmd.Context(), rawDB, d.ProfileID(), name)
				if err != nil {
					return fmt.Errorf("checking vault reveal access: %w", err)
				}
				if !allowed {
					if err := revealgate.RefuseFor("node run vault.secret_get", callerWhy); err != nil {
						return err
					}
				}
			}

			// Resolve credentials: --credential flag → config.credential_id → auto-resolve by platform.
			// This matches the Wails app's getResourceCredentialData pattern.
			var cred *workflow.CredentialUse
			if rawDB != nil {
				connStore := connections.NewStore(rawDB)
				credKey := credentialID // from --credential flag
				configCredential := false
				if credKey == "" {
					if cid, ok := config["credential_id"].(string); ok && cid != "" {
						credKey = cid
						configCredential = true
					}
				}
				// Auto-resolve: if still empty, derive platform from node type and look up.
				if credKey == "" {
					credKey = nodeTypeToPlatform(nodeType)
				}
				if credKey != "" {
					credData, err := d.ResolveCredential(context.Background(), connStore, credKey, d.ProfileID())
					if err == nil && credData != nil {
						// Merge credential data into config (access_token, refresh_token, etc.).
						for k, v := range credData {
							if _, exists := config[k]; !exists {
								config[k] = v
							}
						}
						config["credential"] = credData
						// A send's card keeps no credentials: pinned by id, its
						// approval sends through this connection, not whichever
						// the name picks then.
						chosen := credKey // by id, else the connection the platform name picked
						if id := connStore.PinnedID(context.Background(), credKey, d.ProfileID()); id != "" {
							config["credential_id"], chosen = id, id
						}
						cred = &workflow.CredentialUse{Name: credKey, Platform: credKey, Data: credData}
						// Its own platform, which the node must take
						// (workflow.CheckCredentialPlatform).
						if c, gerr := connStore.Get(context.Background(), chosen, d.ProfileID()); gerr == nil && c != nil {
							cred.Platform = c.Platform
							if c.Label != "" {
								cred.Name = c.Label
							}
						}
						if d.Verbose() {
							fmt.Fprintf(os.Stderr, "  Resolved credential for platform %q\n", credKey)
						}
					} else if credentialID != "" || configCredential {
						// Only error if a credential was named (--credential or config.credential_id).
						return fmt.Errorf("credential resolution failed: %w", err)
					}
					// If auto-resolve fails silently, the node may still work
					// with credentials passed directly in config (e.g., --config '{"token":"..."}').
				}
			}

			// Parse input items
			var inputItems []workflow.Item
			if inputJSON != "" {
				if err := json.Unmarshal([]byte(inputJSON), &inputItems); err != nil {
					// Also try parsing a single object as a one-item array
					var single map[string]interface{}
					if err2 := json.Unmarshal([]byte(inputJSON), &single); err2 != nil {
						return d.InvalidInput("invalid --input JSON (expected array of items or single object): %v", err)
					}
					inputItems = []workflow.Item{{JSON: single}}
				}
			}
			// Default: one empty item (most nodes require at least one input item)
			if len(inputItems) == 0 {
				inputItems = []workflow.Item{{JSON: map[string]interface{}{}}}
			}

			executor := factory()
			input := workflow.NodeInput{
				Items:       inputItems,
				NodeOutputs: map[string][]workflow.Item{},
				WorkflowID:  "cli",
				ExecutionID: "cli-" + uuid.NewString(),
				NodeID:      "cli-node",
				NodeName:    nodeType,
			}

			// The real engine injects these into ctx before every node's
			// Execute (internal/workflow/engine.go's runExecution) — without
			// them here too, any node touching the vault (image or
			// credential save/get) fails with "no database in context"
			// under `node run`, even with rawDB successfully open, since it
			// reads the DB handle from ctx, not from a package-level var.
			ctx := context.Background()
			if rawDB != nil {
				ctx = vault.ContextWithDB(ctx, rawDB)
				ctx = vault.ContextWithProfileID(ctx, d.ProfileID())
			}
			// These environment fields are set by monomind for an org role's
			// local tool process; they are not read from the user's node payload.
			if org, role := os.Getenv("MONOMIND_ORG_NAME"), os.Getenv("MONOMIND_ORG_ROLE"); org != "" && role != "" {
				ctx = workflow.WithTrigger(ctx, workflow.TriggerTypeOrgTool, map[string]interface{}{"org": map[string]interface{}{"name": org, "role": role}})
			}
			// What an agent, the chat or a workflow runs here was written by
			// them, not approved by the user: it runs as a step of a workflow
			// the user hasn't approved, honoring its profile's vault access
			// grant and file/program restrictions, as MCP node_run does.
			if callerWhy != "" {
				ctx = workflow.WithUnapprovedStep(ctx, profiledir.Root(rawDB, d.ProfileID()), "node run")
			}
			ctx = secrets.WithAccessNodeType(secrets.WithAccessNode(ctx, input.NodeID, input.NodeName), nodeType)
			// A node that tells an agent's run from the user's by more than the marker (the browser
			// packages' run gate, publication.register) takes this command's verdict from ctx.
			ctx = workflow.WithAgentCaller(ctx, callerWhy)

			// The config resolves as a workflow step's does: expressions,
			// @img and @secret references, as ctx allows them. The connection's
			// secret goes only to the hosts it names, or, from the user's own
			// terminal, to one the config names as written; an agent's step gets
			// no host of its own, card or always-allow rule alike.
			steps, err := workflow.ResolveStep(ctx, executor, input, cred, config)
			if err != nil {
				return fmt.Errorf("node %s: %w", nodeType, workflow.MaskAgentNodeError(ctx, err))
			}

			// An outbound send started by an agent is queued for approval instead
			// of run (internal/hilsend); this comes before any browser is touched.
			guardCtx := context.Background()
			if rawDB != nil {
				guardCtx = vault.ContextWithProfileID(vault.ContextWithDB(guardCtx, rawDB), d.ProfileID())
			}
			if callerWhy != "" && !operator.ApprovedWorkflowChild(cmd.Context(), rawDB) {
				// The guard tells an agent by hilsend.Detect's markers or by an unapproved run in ctx. Any
				// other caller that is not the user's terminal (the chat's run, a process a workflow node
				// started in an unapproved run, one inside a coder turn that shows no marker, an agent
				// token) is the second kind, like the step below: its send waits for approval. What an
				// approved workflow's node started, and the user's terminal, are asked as before.
				guardCtx = workflow.WithAIAuthored(guardCtx)
			}
			if secrets.RunHasRead(ctx) {
				// A step that read a granted secret is judged where the grant is known, as in a run:
				// nothing publishes it, and a card holds a reference to it, never the value.
				guardCtx = ctx
			}
			var outputs []workflow.NodeOutput
			var pending []workflow.Step
			for _, step := range steps {
				queued, handled, gerr := workflow.RunExecGuardFor(guardCtx, factory(), workflow.NodeInput{Items: step.Input.Items}, step.Config)
				if !handled {
					pending = append(pending, step)
					continue
				}
				if gerr != nil {
					return fmt.Errorf("node %s failed: %w", nodeType, workflow.MaskAgentNodeError(ctx, gerr))
				}
				outputs = workflow.MergeOutputs(outputs, workflow.MaskAgentNodeOutputs(ctx, queued))
			}
			if len(pending) == 0 {
				return renderNodeOutputs(outputFmt, outputs)
			}

			// A browser action of a package that isn't built-in is the user's
			// (nodes.BrowserNode.RunRefusal): refused before a browser is
			// connected, or launched.
			if bn, ok := factory().(*nodes.BrowserNode); ok {
				if err := bn.RunRefusal(workflow.WithAgentCaller(context.Background(), callerWhy)); err != nil {
					return clicore.OperatorOnly("node %s: %v", nodeType, err)
				}
			}

			// Set up browser session provider, bot registry, and config manager for social/browser nodes.
			if needsBrowserSession(nodeType, factory) {
				// Chrome extension only — no Rod/Chromium fallback, sharing
				// another local process's connection when one already exists.
				extLogger := logging.Zerolog().With().Str("component", "extension").Logger()
				if d.Verbose() {
					extLogger = extLogger.Level(zerolog.TraceLevel)
				}
				// When it is not connected, no throwaway automation browser:
				// ConnectBridge launches the user's real Chrome (same mechanism
				// as `login`) so the extension can attach, then waits.
				extBridge, err := d.ConnectBridge(d.ProfileID(), extLogger)
				if err != nil {
					return fmt.Errorf("chrome extension bridge: %w", err)
				}

				hybridProvider := &browserpkg.HybridSessionProvider{
					ExtBridge: extBridge,
					Logger:    extLogger,
				}
				defer hybridProvider.Close()
				defer nodes.CloseHealthObservers()
				nodes.SetGlobalSessionProvider(hybridProvider)
				nodes.SetGlobalBotRegistry(d.BotRegistry)
				nodes.SetGlobalCredentialStore(connections.NewStore(rawDB))

				// Wire up config manager for selector resolution.
				cfgLogger := logging.Zerolog()
				var cfgStore cfgpkg.ConfigStore
				cfgStore = &cfgpkg.DBConfigStore{DB: db}
				rawCfgMgr := cfgpkg.NewConfigManager(d.ConfigDir(), cfgStore, cfgLogger)
				nodes.SetGlobalConfigMgr(&cfgpkg.ConfigManagerAdapter{Mgr: rawCfgMgr})
			}

			var ran []workflow.NodeOutput
			for _, step := range pending {
				stepOutputs, err := executor.Execute(ctx, step.Input, step.Config)
				stepOutputs = workflow.MaskAgentNodeOutputs(ctx, stepOutputs)
				err = workflow.MaskAgentNodeError(ctx, err)
				if rawDB != nil {
					pubOutputs := make([]publication.Output, 0, len(stepOutputs))
					for _, out := range stepOutputs {
						items := make([]map[string]interface{}, 0, len(out.Items))
						for _, item := range out.Items {
							items = append(items, item.JSON)
						}
						pubOutputs = append(pubOutputs, publication.Output{Handle: out.Handle, Items: items})
					}
					entries := publication.Normalize(publication.CaptureInput{NodeType: nodeType, Config: step.Config, Outputs: pubOutputs,
						Source: workflow.PublicationSource(ctx, step.Input)})
					hilsend.Attribute(ctx, rawDB, d.ProfileID(), entries)
					recorded := publication.Record(ctx, publication.NewStore(rawDB, d.ProfileID()), entries, func(msg string) { fmt.Fprintln(os.Stderr, "Warning:", msg) })
					// An approved send's run registered its publication itself, and
					// so spends the approval on it; when tracking failed, the
					// approval is left for registering it by hand.
					hilsend.ConsumeForSend(ctx, rawDB, d.ProfileID(), recorded)
				}

				if errors.Is(err, nodes.ErrUserOnlyBrowserRun) {
					return clicore.OperatorOnly("node %s: %v", nodeType, err)
				}
				if err != nil {
					return fmt.Errorf("node %s failed: %w", nodeType, err)
				}
				ran = workflow.MergeOutputs(ran, stepOutputs)
			}
			// What the steps that ran put out; config is what the first of them ran with.
			config = pending[0].Config

			// Auto-save to people table for profile-scraping nodes.
			if strings.HasSuffix(nodeType, "scrape_profile_info") && rawDB != nil {
				var allItems []workflow.Item
				for _, o := range ran {
					allItems = append(allItems, o.Items...)
				}
				if len(allItems) > 0 {
					peopleSaver := &peoplenodes.PeopleSaveNode{}
					saveInput := workflow.NodeInput{Items: allItems}
					_, saveErr := peopleSaver.Execute(ctx, saveInput, config)
					if saveErr != nil {
						fmt.Fprintf(os.Stderr, "  Warning: failed to save profiles to people table: %v\n", saveErr)
					} else {
						fmt.Fprintf(os.Stderr, "  Saved %d profile(s) to people table\n", len(allItems))
					}
				}
			}

			// Auto-save posts to posts table after list_user_posts.
			if strings.HasSuffix(nodeType, "list_user_posts") && rawDB != nil {
				var allItems []workflow.Item
				for _, o := range ran {
					allItems = append(allItems, o.Items...)
				}
				if len(allItems) > 0 && d.ProfileID() == "" {
					fmt.Fprintln(os.Stderr, "  Warning: posts not saved — no profile selected (pass --profile)")
				} else if len(allItems) > 0 {
					saved, skipped, failed := savePostsToDB(ctx, rawDB, allItems, nodeType, config, d.ProfileID())
					fmt.Fprintf(os.Stderr, "  Saved %d post(s) to posts table (%d skipped, %d failed)\n", saved, skipped, failed)
				}
			}

			// Auto-save comments to post_comments table after list_post_comments.
			if strings.HasSuffix(nodeType, "list_post_comments") && rawDB != nil {
				var allItems []workflow.Item
				for _, o := range ran {
					allItems = append(allItems, o.Items...)
				}
				if len(allItems) > 0 {
					autoSaveComments(ctx, rawDB, nodeType, config, allItems, d.ProfileID(), os.Stderr)
				}
			}

			return renderNodeOutputs(outputFmt, workflow.MergeOutputs(outputs, ran))
		},
	}

	cmd.Flags().StringVar(&configJSON, "config", "", "Node config as JSON object")
	cmd.Flags().StringVar(&inputJSON, "input", "", "Input items as JSON array of {\"json\":{...}} objects, or a single JSON object")
	cmd.Flags().BoolVar(&stdinPayload, "stdin", false, `Read {"config":{...},"input":[...]} from stdin instead of --config/--input (keeps secrets out of argv)`)
	cmd.Flags().StringVar(&outputFmt, "output", "pretty", "Output format: pretty|json|jsonl")
	cmd.Flags().StringVar(&credentialID, "credential", "", "Connection ID or platform name for credential lookup (auto-resolved from node type if omitted)")
	return cmd
}

// closeTypeMatches returns up to 8 sorted case-insensitive substring matches
// for query in candidates.
func closeTypeMatches(query string, candidates []string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	sorted := make([]string, len(candidates))
	copy(sorted, candidates)
	sort.Strings(sorted)
	var matches []string
	for _, t := range sorted {
		lt := strings.ToLower(t)
		if strings.Contains(lt, q) || strings.Contains(q, lt) {
			matches = append(matches, t)
			if len(matches) == 8 {
				break
			}
		}
	}
	return matches
}

// renderNodeOutputs prints a node run's outputs in the --output format.
func renderNodeOutputs(outputFmt string, outputs []workflow.NodeOutput) error {
	switch outputFmt {
	case "json":
		result := map[string]interface{}{}
		for _, o := range outputs {
			items := o.Items
			if items == nil {
				items = []workflow.Item{}
			}
			result[o.Handle] = items
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(result)

	case "jsonl":
		for _, o := range outputs {
			for _, item := range o.Items {
				b, _ := json.Marshal(map[string]interface{}{
					"handle": o.Handle,
					"json":   item.JSON,
				})
				fmt.Println(string(b))
			}
		}
		return nil

	default: // table / pretty
		for _, o := range outputs {
			if len(outputs) > 1 {
				fmt.Printf("\n── handle: %s (%d items) ──\n", o.Handle, len(o.Items))
			}
			for i, item := range o.Items {
				if len(o.Items) > 1 {
					fmt.Printf("  [%d] ", i)
				} else {
					fmt.Print("  ")
				}
				b, _ := json.MarshalIndent(item.JSON, "  ", "  ")
				fmt.Println(string(b))
			}
		}
		totalItems := 0
		for _, o := range outputs {
			totalItems += len(o.Items)
		}
		fmt.Printf("\n✓  %d output handle(s), %d total item(s)\n", len(outputs), totalItems)
		return nil
	}
}

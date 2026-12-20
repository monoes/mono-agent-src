package orggrant

import (
	"sort"
	"strings"

	"github.com/monoes/mono-agent/internal/action"
	"github.com/monoes/mono-agent/internal/orgdesign"
	"github.com/monoes/mono-agent/internal/workflow"
)

// OutboundNodes lists the nodes of wf that may act on the outside world or
// can't be shown not to. A grant to a workflow with any of them defaults to
// approval "required" and tier irreversible (C-34), so a person approves
// its calls even at autonomy mid.
//
// The classifier is deny-by-default: only the node types in readOnlyNodes,
// the config-dependent reads in readOnlyByConfig, and the official read
// actions in readOnlyActions whose installed definition checks out are not
// outbound. Every other type counts, including unknown and future ones and
// every other installed automation package's actions. A false positive costs one extra
// decision, a false negative an unreviewed side effect.
func OutboundNodes(wf *workflow.Workflow) []string {
	if wf == nil {
		return nil
	}
	var out []string
	for _, n := range wf.Nodes {
		if n.Disabled {
			continue
		}
		if isOutboundNode(n) {
			label := n.Type
			if n.Name != "" {
				label = n.Name + " (" + n.Type + ")"
			}
			out = append(out, label)
		}
	}
	sort.Strings(out)
	return out
}

func isOutboundNode(n workflow.WorkflowNode) bool {
	t := n.Type
	if readOnlyNodes[t] {
		return false
	}
	if read, ok := readOnlyByConfig[t]; ok {
		return !read(n.Config)
	}
	if methods, ok := readOnlyActions[t]; ok {
		return !installedActionReadOnly(t, methods)
	}
	return true
}

// readOnlyNodes are the built-in node types reviewed as reading or shaping
// data without acting on the outside world, each checked against its
// implementation. Keep this list exact: no prefix or suffix rules, since
// installed automation packages choose their own action names (and may not
// use a built-in namespace as their id: automation.ReservedID).
var readOnlyNodes = setOf(
	// Triggers the engine passes through without running anything.
	"trigger.manual", "trigger.org", "trigger.schedule", "trigger.webhook",
	"trigger.local_file",
	// Control flow and data shaping (core.code: readOnlyByConfig);
	// core.human_in_loop waits for a person.
	"core.aggregate", "core.compare_datasets", "core.filter",
	"core.human_in_loop", "core.if", "core.limit", "core.merge",
	"core.remove_duplicates", "core.set", "core.sort", "core.split_in_batches",
	"core.stop_error", "core.switch", "core.wait", "core.noop",
	// core.form serves the next page of a trigger.form's form and waits.
	"core.form",
	// core.respond_webhook only answers the webhook request that started
	// the run; in any other run (a granted call) it does nothing.
	"core.respond_webhook",
	// core.respond_chat only writes into the chat session that started the
	// run (trigger.chat); without one it fails.
	"core.respond_chat",
	"data.compression", "data.crypto", "data.datetime", "data.html",
	"data.markdown", "data.xml",
	// n8n-parity data shaping: pure transforms of the items (convert/
	// extract work on item data; jwt/totp only compute).
	"data.convert_to_file", "data.debug_helper", "data.extract_from_file",
	"data.ical", "data.jwt", "data.rename_keys", "data.split_out",
	"data.summarize", "data.totp", "image.edit",
	// Text chunking and document loading (from item data or local files).
	"vector.split_text", "vector.load_document",
	// Image transforms write a new derived file; image.info only reads.
	"image.adjust", "image.convert", "image.crop", "image.info",
	"image.resize", "image.thumbnail",
	"image.vault_get", "vault.secret_get",
	// Reads over the network.
	"comm.email_read", "system.rss_read",
	"ai.read_page", // static GET, SSRF-guarded, no browser
	// AI with no tools: ai.choose and ai.decide are Jev decisions (their
	// input goes to the decision provider's API: TypeSafe's, or a provider
	// on this machine; in a run an org started or an AI wrote, a provider on
	// another host is refused at run time, internal/nodes/decisionclient,
	// since classification here cannot see which provider a node resolves
	// to; core.human_in_loop's auto_decide likewise). The other ai.* are
	// deprecated stubs that fail without doing anything (ai.agent is left
	// out regardless).
	"ai.choose", "ai.decide",
	// ai.guardrails: local pattern checks, plus model-judged checks whose
	// turns only judge the text and answer with a JSON verdict.
	"ai.guardrails",
	"ai.chat", "ai.classify", "ai.embed", "ai.extract", "ai.transform",
	// A removed feature's stub: it fails without doing anything.
	"image.remove_background",
	// Bookkeeping in mono-agent's own stores: nothing leaves the machine
	// and nothing is overwritten beyond the rows the node owns.
	// discovery.search_jobs reads public job boards with GETs.
	"people.save", "people.sync_outlook_message",
	"agent.memory", // the profile's own chat-memory rows (no model turn)
	// AI sub-nodes: config read by their root, never run as steps.
	"ai.model", "ai.memory", "ai.output_parser",
	"applications.create", "applications.list",
	"applications.prepare", "applications.set_status", "applications.tag",
	"discovery.search_jobs", "documents.render", "image.vault_save", "publication.register",
	// Legacy unprefixed names (noderegistry.Build's aliases) of the above.
	"aggregate", "filter", "if", "limit", "merge", "set", "sort",
	"switch", "wait", "compression", "crypto", "datetime", "html",
	"markdown", "xml", "email_read", "rss_read",
)

// readOnlyActions are the official browser automations' read actions
// (automations/*/actions, sideEffects "read"), each with the native bot
// methods it calls. The name alone is not trusted: the action runs from an
// installed package that can be updated or edited, so installedActionReadOnly
// checks the installed definition every time and fails closed.
var readOnlyActions = map[string][]string{
	"hackernews.get_post_metrics":    nil,
	"hackernews.list_comments":       nil,
	"instagram.export_followers":     {"fetch_followers_list"},
	"instagram.extract_post_data":    {"scrape_post_data"},
	"instagram.find_by_keyword":      {"find_post_authors"},
	"instagram.list_post_comments":   {"list_post_comments"},
	"instagram.list_user_posts":      {"list_user_posts"},
	"instagram.scrape_profile_info":  {"get_user_info"},
	"linkedin.export_followers":      {"list_followers"},
	"linkedin.find_by_keyword":       {"search_people"},
	"linkedin.list_post_comments":    {"list_post_comments"},
	"linkedin.list_user_posts":       {"list_user_posts"},
	"linkedin.scrape_profile_info":   {"get_profile_data"},
	"producthunt.get_launch_metrics": {"get_launch_metrics"},
	"producthunt.list_comments":      {"list_comments"},
	"tiktok.export_followers":        {"list_followers"},
	"tiktok.find_by_keyword":         {"search_videos"},
	"tiktok.list_user_videos":        {"list_user_videos"},
	"tiktok.list_video_comments":     {"list_video_comments"},
	"tiktok.scrape_profile_info":     {"get_profile_data"},
	"x.export_followers":             {"list_followers"},
	"x.find_by_keyword":              {"search_posts"},
	"x.scrape_profile_info":          {"get_profile_data"},
}

// readStepTypes are the action step types that only navigate, read the
// page or keep run state. Anything else (click, type, page_script, upload,
// download, http_fetch_in_page, call_action, …) fails the check.
var readStepTypes = setOf(
	"navigate", "wait", "extract_text", "extract_attribute", "extract_table",
	"condition", "transform", "set_variable", "save_data", "log",
	"update_progress", "mark_failed",
)

// installedActionReadOnly reports whether the installed definition of the
// automation action nodeType still only reads: an official ("builtin"
// trust) package, sideEffects read or none, and every step (nested and in
// called fragments) a read step or one of methods, none marked sideEffect.
// Anything it cannot load or verify counts as not read-only.
func installedActionReadOnly(nodeType string, methods []string) bool {
	pkgID, name, _ := strings.Cut(nodeType, ".")
	src := action.CurrentDefSource()
	if src == nil {
		return false
	}
	pkg := src.Package(pkgID)
	if pkg == nil || action.PackageTrust(pkg) != "builtin" {
		return false
	}
	def, err := action.GetLoader().Load(pkgID, name)
	if err != nil || def == nil {
		return false
	}
	if level := strings.ToLower(strings.TrimSpace(def.SideEffects)); level != "read" && level != "none" {
		return false
	}
	return stepsReadOnly(def.Steps, pkg, setOf(methods...), map[string]bool{})
}

func stepsReadOnly(steps []action.StepDef, pkg action.PackageContext, methods, seen map[string]bool) bool {
	for _, s := range steps {
		if s.SideEffect || !stepsReadOnly(s.Steps, pkg, methods, seen) {
			return false
		}
		switch {
		case readStepTypes[s.Type]:
		case s.Type == "call_bot_method":
			if !methods[s.MethodName] {
				return false
			}
		case s.Type == "call_fragment":
			if seen[s.Fragment] {
				continue
			}
			seen[s.Fragment] = true
			f, err := pkg.Fragment(s.Fragment)
			if err != nil || f == nil || !stepsReadOnly(f.Steps, pkg, methods, seen) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// readOnlyByConfig are node types that read or write depending on their
// config; the function reports whether this config only reads.
var readOnlyByConfig = map[string]func(map[string]interface{}) bool{
	"http.request":     httpReadOnly,
	"http_request":     httpReadOnly,
	"data.spreadsheet": spreadsheetReadOnly,
	"spreadsheet":      spreadsheetReadOnly,
	// comm.outlook_read / comm.outlook_send are aliases of
	// service.outlook_mail, which runs both config shapes.
	"comm.outlook_read":    outlookLegacyReadOnly,
	"comm.outlook_send":    outlookLegacyReadOnly,
	"service.outlook_mail": outlookLegacyReadOnly,
	"core.data_table":      dataTableReadOnly,
	"core.evaluation":      evaluationReadOnly,
	"core.code":            codeReadOnly,
	"code":                 codeReadOnly,
}

// codeReadOnly: JavaScript runs in goja with only the items bound. Python
// runs the system python3, which can do anything the user can.
func codeReadOnly(cfg map[string]interface{}) bool {
	lang, _ := cfg["language"].(string)
	return lang != "python"
}

// httpReadOnly: GET (the node's default) and HEAD. A templated method is
// not known until run time, so it counts as a write. GET is not harmless
// on the wire (some APIs act on it, and a query string can carry data
// out); it is still left to the consequential tier.
func httpReadOnly(cfg map[string]interface{}) bool {
	method, _ := cfg["method"].(string)
	return method == "" || strings.EqualFold(method, "GET") || strings.EqualFold(method, "HEAD")
}

// outlookLegacyReadOnly: only the legacy comm.outlook_read shape — no
// operation and none of the send keys — reads (service.outlook_mail runs it
// as an IMAP list_messages). Every config with an operation stays outbound,
// as service.outlook_mail always was.
func outlookLegacyReadOnly(cfg map[string]interface{}) bool {
	if op, _ := cfg["operation"].(string); op != "" {
		return false
	}
	for _, k := range []string{"to", "subject", "body"} {
		if _, ok := cfg[k]; ok {
			return false
		}
	}
	return true
}

// evaluationReadOnly: recording a case's inputs, scoring it (model turns
// only judge the text) and routing are bookkeeping; setOutputs (the
// default operation) writes into the dataset row, a data table or a sheet.
func evaluationReadOnly(cfg map[string]interface{}) bool {
	op, _ := cfg["operation"].(string)
	return op == "setInputs" || op == "setMetrics" || op == "checkIfEvaluating"
}

// dataTableReadOnly: reading rows or listing tables, and inserting rows or
// creating a table (bookkeeping in the profile's own tables, overwriting
// nothing). Updates, deletes, renames and clears change what other runs
// may own.
func dataTableReadOnly(cfg map[string]interface{}) bool {
	op, _ := cfg["operation"].(string)
	if res, _ := cfg["resource"].(string); res == "table" {
		return op == "list" || op == "create" || op == ""
	}
	switch op {
	case "", "insert", "get", "rowExists", "rowNotExists":
		return true
	}
	return false
}

func spreadsheetReadOnly(cfg map[string]interface{}) bool {
	op, _ := cfg["operation"].(string)
	return op == "read_csv" || op == "read_xlsx"
}

// outboundNodes and outboundPrefixes name the registered node types
// reviewed as outbound. isOutboundNode doesn't need them (everything off
// the read-only lists is outbound); they exist so the registry test can
// tell a reviewed outbound type from one nobody classified.
var outboundNodes = setOf(
	"agent.ask", "ai.agent", // agents that can run tools
	// Local agent turns in the workspace-write sandbox: nothing in the
	// node keeps the runtime from using its tools.
	"ai.extract_page", "applications.evaluate",
	// Queues a coder task for a person to start: it acts on nothing itself,
	// but what it queues can, so a grant needs a decision.
	"ai.task",
	"browser.jev",  // goal-driven agent in the user's browser
	"browser.read", // reads any page of the user's logged-in browser into the run
	"mcp.call",     // calls any tool of an arbitrary MCP server
	// Runs another workflow, which may contain any outbound node.
	"core.execute_workflow",
	"http.ftp", "http.ssh", "system.execute_command",
	"http.graphql",
	"data.write_binary_file", // writes any local path
	"data.read_write_file",   // writes any local path
	"vault.secret_save",      // overwrites credentials
	// Reads a Gmail account with its token and writes contacts into People.
	"people.import_gmail_contacts",
)

var outboundPrefixes = []string{
	"comm.", "service.", "action.", "db.", "org.",
	// API packages (app.*) call third-party APIs; queue.* publish to
	// brokers; vector.embed/store call embedding and vector-store APIs.
	"app.", "queue.", "vector.",
	// Browser automations; their read actions are in readOnlyActions.
	"gemini.", "hackernews.", "instagram.", "linkedin.", "producthunt.",
	"tiktok.", "x.",
}

// classifiedOutbound also covers the readOnlyActions, which are outbound
// whenever their installed definition fails the check.
func classifiedOutbound(t string) bool {
	if outboundNodes[t] {
		return true
	}
	for _, p := range outboundPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func setOf(types ...string) map[string]bool {
	m := make(map[string]bool, len(types))
	for _, t := range types {
		m[t] = true
	}
	return m
}

// GrantTier is the decision tier a call to a granted automation gets when
// it needs a decision (plan §7.7): irreversible with outbound nodes,
// consequential otherwise.
func GrantTier(outbound []string) string {
	if len(outbound) > 0 {
		return orgdesign.TierIrreversible
	}
	return orgdesign.TierConsequential
}

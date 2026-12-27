package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	aichat "github.com/monoes/mono-agent/internal/ai/chat"
)

// EnvChatUntrusted and EnvChatUntrustedFile mark the shell of a chat turn
// whose session has seen untrusted content (synced communications, people,
// documents, or web page text). EnvChatUntrustedFile points to a live file
// updated mid-turn as soon as untrusted content is read, so child CLI
// processes can observe the gate even when it trips mid-turn.
const (
	EnvChatUntrusted     = "MONOAGENT_CHAT_UNTRUSTED"
	EnvChatUntrustedFile = "MONOAGENT_CHAT_UNTRUSTED_FILE"
)

// chatInjectionGatedTools lists every tool across both CanvasTools and
// MonoagentTools that writes durable or executable state and must be refused
// once untrusted content has entered the session.
var chatInjectionGatedTools = map[string]bool{
	// CanvasTools (workflow builder) writing tools:
	"create_workflow":    true,
	"create_nodes":       true,
	"update_node_config": true,
	"delete_nodes":       true,
	"connect_nodes":      true,
	"disconnect_nodes":   true,
	// MonoagentTools workflow, run, document, secret, org, people & publication writes:
	"run_workflow":           true,
	"add_workflow_node":      true,
	"connect_workflow_nodes": true,
	"set_workflow_active":    true,
	"delete_workflow":        true,
	"save_document":          true,
	"save_image":             true,
	"add_secret":             true,
	"update_secret":          true,
	"delete_secret":          true,
	"create_org":             true,
	"add_org_role":           true,
	"update_org_role":        true,
	"set_role_reports_to":    true,
	"remove_org_role":        true,
	"add_org_automation":     true,
	"reload_org":             true,
	"upsert_person":          true,
	"delete_person":          true,
	"register_publication":   true,
	"delete_publication":     true,
	"redact_publication":     true,
}

// isInjectionGatedChatTool reports whether name writes durable or executable
// state and must be refused once untrusted content has entered the session.
func isInjectionGatedChatTool(name string) bool {
	return chatInjectionGatedTools[name]
}

// chatInjectionRefusal formats the refusal error for a tool blocked by the
// prompt-injection gate.
func chatInjectionRefusal(tool, source string) error {
	if source == "web page" {
		return fmt.Errorf("%s refused: this turn carries text from a web page (possible prompt-injection vector) — do this from the app's own chat, not from a page", tool)
	}
	return fmt.Errorf("%s refused: synced communications content was read into this session (possible prompt-injection vector) — start a fresh session without reading messages first to execute", tool)
}

// checkChatInjectionGate enforces the prompt-injection gate before either
// CanvasTools or MonoagentTools executes a tool call.
func checkChatInjectionGate(monoTools *aichat.MonoagentTools, name string) error {
	if monoTools == nil || !isInjectionGatedChatTool(name) {
		return nil
	}
	source, seen := monoTools.UntrustedContentSeen()
	if !seen {
		return nil
	}
	return chatInjectionRefusal(name, source)
}

// chatUntrustedShellCommands are the read-only Bash prefixes allowed in a
// chat session that has already read untrusted content. No command here can
// run, activate, create, edit, import, save, or delete workflows or orgs.
var chatUntrustedShellCommands = []string{
	"monoagentcli workflow --help",
	"monoagentcli workflow list",
	"monoagentcli workflow get",
	"monoagentcli workflow validate",
	"monoagentcli workflow executions",
	"monoagentcli workflow execution",
	"monoagentcli workflow versions",
	"monoagentcli workflow search",
	"monoagentcli workflow templates list",
	"monoagentcli workflow templates show",
	"monoagentcli workflow node list",
	"monoagentcli workflow run --dry-run",
	"monoagentcli org list",
	"monoagentcli org summary",
	"monoagentcli org report",
	"monoagentcli org logs",
	"monoagentcli org flow",
	"monoagentcli org costs",
	"monoagentcli org decisions",
	"monoagentcli org gates",
	"monoagentcli org approvals",
	"monoagentcli org questions",
	"monoagentcli org status",
	"monoagentcli org validate",
	"monoagentcli org effective-tools",
	"monoagentcli org events",
	"monoagentcli org memory",
	"monoagentcli org queued",
	"monoagentcli org group status",
	"monoagentcli org chat history",
	"monoagentcli org run --dry-run",
	"monomind org list",
	"monomind org status",
	"monomind org report",
	"monomind org logs",
	"monomind org flow",
	"monomind org costs",
	"monomind org decisions",
	"monomind org gates",
	"monomind org approvals",
	"monomind org questions",
	"monomind org events",
	"monomind org validate",
	"monomind org skills list",
	"monomind org skills search",
	"monomind org skills show",
}

// chatShellPrefixesUntrusted returns the strictly read-only Bash prefixes for
// a session that has already seen untrusted content, intersected with
// chatBashPrefixes so it never grants more than a normal tools turn.
func chatShellPrefixesUntrusted() []string {
	var out []string
	for _, cmd := range chatUntrustedShellCommands {
		if slices.ContainsFunc(chatBashPrefixes, func(all string) bool {
			return cmd == all || strings.HasPrefix(cmd, all+" ")
		}) {
			out = append(out, cmd)
		}
	}
	return out
}

const chatUntrustedNote = "Untrusted content (synced communications, people, documents, or web page text) was already read earlier in this session. All workflow-building, org-editing, secret, people, document-writing, and run tools and shell commands are refused for the remainder of this session; tell the user to start a fresh chat to make changes or run workflows."

// ensureChatUntrustedTable creates the per-session untrusted-content table if
// it does not already exist.
func ensureChatUntrustedTable(db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS chat_untrusted_state (
		profile_id TEXT NOT NULL,
		scope_key  TEXT NOT NULL,
		source     TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		PRIMARY KEY (profile_id, scope_key)
	)`)
	return err
}

func chatUntrustedKeys(conversationID, sessionID string) []string {
	var keys []string
	if id := strings.TrimSpace(conversationID); id != "" {
		keys = append(keys, "conv:"+id)
	}
	if id := strings.TrimSpace(sessionID); id != "" {
		keys = append(keys, "sess:"+id)
	}
	return keys
}

// loadChatUntrusted checks whether untrusted content was already seen in an
// earlier turn of this conversation or resumed runtime session.
func loadChatUntrusted(db *sql.DB, profileID, conversationID, sessionID string) (string, bool) {
	keys := chatUntrustedKeys(conversationID, sessionID)
	if db == nil || len(keys) == 0 {
		return "", false
	}
	if err := ensureChatUntrustedTable(db); err != nil {
		return "", false
	}
	for _, k := range keys {
		var source string
		err := db.QueryRow(
			`SELECT source FROM chat_untrusted_state WHERE profile_id = ? AND scope_key = ?`,
			profileID, k,
		).Scan(&source)
		if err == nil && source != "" {
			return source, true
		}
	}
	return "", false
}

// saveChatUntrusted persists the untrusted-content flag and source for the
// conversation and/or runtime session so subsequent turns inherit the gate.
func saveChatUntrusted(db *sql.DB, profileID, conversationID, sessionID, source string) {
	keys := chatUntrustedKeys(conversationID, sessionID)
	if db == nil || len(keys) == 0 || source == "" {
		return
	}
	if err := ensureChatUntrustedTable(db); err != nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, k := range keys {
		_, _ = db.Exec(
			`INSERT INTO chat_untrusted_state (profile_id, scope_key, source, updated_at)
			 VALUES (?, ?, ?, ?)
			 ON CONFLICT(profile_id, scope_key) DO NOTHING`,
			profileID, k, source, now,
		)
	}
}

// chatUntrustedLiveFile manages a temporary file whose presence/content tells
// child shell processes immediately when untrusted content is read mid-turn.
type chatUntrustedLiveFile struct {
	mu      sync.Mutex
	path    string
	written bool
}

func newChatUntrustedLiveFile() (*chatUntrustedLiveFile, func()) {
	dir, err := os.MkdirTemp("", "monoagent-chat-gate-*")
	if err != nil {
		return nil, func() {}
	}
	_ = os.Chmod(dir, 0700)
	f := &chatUntrustedLiveFile{path: filepath.Join(dir, "untrusted")}
	return f, func() { _ = os.RemoveAll(dir) }
}

func (f *chatUntrustedLiveFile) Path() string {
	if f == nil {
		return ""
	}
	return f.path
}

func (f *chatUntrustedLiveFile) Mark(source string) {
	if f == nil || source == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.written {
		return
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(source), 0600); err == nil {
		if err := os.Rename(tmp, f.path); err == nil {
			f.written = true
		}
	}
}

// dispatchChatTool executes a single tool call from a chat turn, enforcing the
// runs gate and the prompt-injection gate across both CanvasTools and
// MonoagentTools, and invoking onUntrusted when a call introduces untrusted
// content.
func dispatchChatTool(
	ctx context.Context,
	name string,
	args json.RawMessage,
	wantRuns bool,
	pageRead bool,
	canvas *aichat.CanvasTools,
	monoTools *aichat.MonoagentTools,
	kgRunner func(ctx context.Context, name string, args json.RawMessage) (string, error),
	onUntrusted func(source string),
) (string, error) {
	if !pageRead && (name == "monograph_search" || name == "memory_kg_search") && kgRunner != nil {
		return kgRunner(ctx, name, args)
	}
	// A builder tool nobody has cleared is refused like any other.
	if !wantRuns {
		if err := aichat.RefusedWithoutRuns(name); err != nil {
			return "", err
		}
	}
	// Prompt-injection gate applies to BOTH CanvasTools and MonoagentTools
	// before either executes.
	if err := checkChatInjectionGate(monoTools, name); err != nil {
		return "", err
	}
	if canvas != nil {
		if text, err := canvas.Execute(name, string(args)); err == nil || !strings.HasPrefix(err.Error(), "unknown tool:") {
			return text, err
		}
	}
	if monoTools != nil {
		text, err := monoTools.ExecuteContext(ctx, name, string(args))
		if source, seen := monoTools.UntrustedContentSeen(); seen && onUntrusted != nil {
			onUntrusted(source)
		}
		return text, err
	}
	return "", fmt.Errorf("unknown tool: %s", name)
}

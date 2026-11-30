package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/monoes/mono-agent/internal/hilscrub"
	"slices"
	"sort"
	"strings"

	"github.com/monoes/mono-agent/internal/commsync"
	"github.com/monoes/mono-agent/internal/hilsend"
	"github.com/monoes/mono-agent/internal/operator"
	"github.com/monoes/mono-agent/internal/workflow"
)

// ── node tools ───────────────────────────────────────────────────────────────

// nodeCategory mirrors the CLI's node list categorization.
func nodeCategory(t string) string {
	legacy := map[string]string{
		"mysql": "database", "postgres": "database", "mongodb": "database", "redis": "database",
		"github": "service", "notion": "service", "airtable": "service", "jira": "service",
		"linear": "service", "asana": "service", "stripe": "service", "shopify": "service",
		"salesforce": "service", "hubspot": "service", "google_sheets": "service",
		"gmail": "service", "google_drive": "service",
		"datetime": "data", "crypto": "data", "html": "data", "xml": "data",
		"markdown": "data", "spreadsheet": "data", "compression": "data", "write_binary_file": "data",
	}
	switch {
	case strings.HasPrefix(t, "trigger."):
		return "trigger"
	case strings.HasPrefix(t, "core."), strings.HasPrefix(t, "control."):
		return "control"
	case strings.HasPrefix(t, "http."):
		return "http"
	case strings.HasPrefix(t, "system."):
		return "system"
	case strings.HasPrefix(t, "comm."):
		return "communication"
	case strings.HasPrefix(t, "ai."), strings.HasPrefix(t, "agent."), strings.HasPrefix(t, "browser."):
		return "ai"
	case strings.HasPrefix(t, "instagram."), strings.HasPrefix(t, "linkedin."),
		strings.HasPrefix(t, "x."), strings.HasPrefix(t, "tiktok."),
		strings.HasPrefix(t, "hackernews."), strings.HasPrefix(t, "producthunt."),
		strings.HasPrefix(t, "gemini."):
		return "browser/social"
	case strings.HasPrefix(t, "people."):
		return "people"
	case strings.HasPrefix(t, "db."), strings.HasPrefix(t, "mysql."), strings.HasPrefix(t, "postgres."):
		return "database"
	case strings.HasPrefix(t, "service."):
		return "service"
	case strings.HasPrefix(t, "data."):
		return "data"
	case legacy[t] != "":
		return legacy[t]
	default:
		return "other"
	}
}

// nodeTitle derives a human-friendly title from a node type string
// ("service.google_sheets" -> "Google Sheets").
func nodeTitle(t string) string {
	name := t
	if i := strings.Index(t, "."); i >= 0 {
		name = t[i+1:]
	}
	words := strings.Split(name, "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// nodeMatches reports whether every word of search is in the node's type or
// title, in any case and with "_" and "." read as spaces.
func nodeMatches(t, search string) bool {
	plain := strings.NewReplacer("_", " ", ".", " ")
	hay := strings.ToLower(t + " " + plain.Replace(t) + " " + nodeTitle(t))
	for _, word := range strings.Fields(strings.ToLower(search)) {
		if !strings.Contains(hay, word) && !strings.Contains(hay, plain.Replace(word)) {
			return false
		}
	}
	return true
}

func toolNodeList(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Category string `json:"category"`
		Search   string `json:"search"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	types := rt.registryOrDefault().Types()
	// Triggers run through the trigger manager, not the registry: list them
	// from their embedded schemas so an agent can find one to start with.
	for _, t := range workflow.ListEmbeddedSchemas() {
		if strings.HasPrefix(t, "trigger.") {
			types = append(types, t)
		}
	}
	sort.Strings(types)
	types = slices.Compact(types)
	out := []map[string]interface{}{}
	for _, t := range types {
		cat := nodeCategory(t)
		if a.Category != "" && cat != a.Category {
			continue
		}
		if !nodeMatches(t, a.Search) {
			continue
		}
		out = append(out, map[string]interface{}{
			"type":     t,
			"category": cat,
			"title":    nodeTitle(t),
		})
	}
	return out, nil
}

func toolNodeSchema(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Type string `json:"type"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Type == "" {
		return nil, fmt.Errorf("type is required")
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	// Trigger types (trigger.schedule, trigger.webhook, ...) have embedded
	// schemas but no executor in the registry; accept either source.
	registry := rt.registryOrDefault()
	hasSchema := false
	for _, name := range workflow.ListEmbeddedSchemas() {
		if name == a.Type {
			hasSchema = true
			break
		}
	}
	if !registry.Has(a.Type) && !hasSchema {
		return nil, fmt.Errorf("unknown node type %q — use node_list to see all types", a.Type)
	}
	schema, err := workflow.LoadDefaultSchema(a.Type)
	if err != nil {
		return nil, fmt.Errorf("load schema: %w", err)
	}
	return map[string]interface{}{
		"type":   a.Type,
		"schema": schema,
	}, nil
}

// ── Human-in-Loop tools ──────────────────────────────────────────────────────

type hilItem struct {
	ID           string                 `json:"id"`
	ExecutionID  string                 `json:"execution_id"`
	WorkflowID   string                 `json:"workflow_id"`
	WorkflowName string                 `json:"workflow_name"`
	NodeID       string                 `json:"node_id"`
	NodeName     string                 `json:"node_name"`
	Status       string                 `json:"status"`
	ReadonlyData map[string]interface{} `json:"readonly_data"`
	EditableData map[string]interface{} `json:"editable_data"`
	CreatedAt    string                 `json:"created_at"`
	// Kind is "send" for an outbound send an agent prepared, and Send then
	// who it goes to; hil_get has the whole card.
	Kind string                 `json:"kind,omitempty"`
	Send map[string]interface{} `json:"send,omitempty"`
}

func toolHilList(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	hilscrub.Ensure(ctx, rt.db.DB, profileOf(ctx))
	rows, err := rt.db.DB.QueryContext(ctx,
		`SELECT h.id, h.execution_id, h.workflow_id, h.node_id, h.node_name, h.status,
		        h.readonly_data, h.editable_data, h.node_config, h.created_at, COALESCE(w.name,'')
		 FROM hil_pending h
		 LEFT JOIN workflows w ON w.id = h.workflow_id
		 WHERE h.status = 'pending' AND h.profile_id = ?
		 ORDER BY h.created_at ASC`,
		profileOf(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("query HIL items: %w", err)
	}
	defer rows.Close()

	items := []hilItem{}
	sends := map[string]*hilsend.Payload{}
	for rows.Next() {
		var it hilItem
		var roRaw, edRaw, cfgRaw string
		if err := rows.Scan(&it.ID, &it.ExecutionID, &it.WorkflowID, &it.NodeID, &it.NodeName,
			&it.Status, &roRaw, &edRaw, &cfgRaw, &it.CreatedAt, &it.WorkflowName); err != nil {
			return nil, fmt.Errorf("scan HIL item: %w", err)
		}
		roRaw, edRaw = hilscrub.Mask(rt.db.DB, profileOf(ctx), it.ID, roRaw), hilscrub.Mask(rt.db.DB, profileOf(ctx), it.ID, edRaw)
		_ = json.Unmarshal([]byte(roRaw), &it.ReadonlyData)
		_ = json.Unmarshal([]byte(edRaw), &it.EditableData)
		if send := hilsend.FromRow(it.ID, it.Status, roRaw, edRaw, hilscrub.Mask(rt.db.DB, profileOf(ctx), it.ID, cfgRaw)); send != nil {
			sends[it.ID] = send
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate HIL items: %w", err)
	}
	// A reply token in an item's data can answer a reply that opens once
	// the item is approved: an agent doesn't get it (workflow.ReplyRedactor).
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ExecutionID
	}
	rr := workflow.NewReplyRedactor(ctx, rt.db.DB, ids...)
	for i := range items {
		items[i].ReadonlyData, items[i].EditableData = rr.Map(items[i].ReadonlyData), rr.Map(items[i].EditableData)
		if p := sends[items[i].ID]; p != nil {
			summary, err := agentHilView(rr, map[string]interface{}{"action": p.Action, "channel": p.Channel,
				"recipient": p.Recipient, "preparedBy": p.PreparedBy}, hilListTextRunes)
			if err != nil {
				return nil, err
			}
			items[i].Kind, items[i].Send = "send", summary
		}
	}
	if len(items) > 0 {
		// What the items hold came from mail, pages and agents.
		rt.sawUntrustedKnowledge(profileOf(ctx), hilUntrustedSource)
	}
	return items, nil
}

func toolHilApprove(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ID   string                 `json:"id"`
		Data map[string]interface{} `json:"data"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.ID == "" {
		return nil, fmt.Errorf("id is required")
	}
	if a.Data == nil {
		a.Data = map[string]interface{}{}
	}
	edited, err := json.Marshal(a.Data)
	if err != nil {
		return nil, fmt.Errorf("render data: %w", err)
	}
	if err := workflow.CheckReplyEdit(string(edited)); err != nil {
		return nil, err
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	if err := operator.ItemRefusal(ctx, rt.db.DB, profileOf(ctx), a.ID); err != nil {
		return nil, err
	}
	var execID string
	if err := rt.db.DB.QueryRowContext(ctx, `SELECT execution_id FROM hil_pending WHERE id = ? AND profile_id = ?`, a.ID, profileOf(ctx)).Scan(&execID); err == nil && s.startedRun(execID) {
		return nil, fmt.Errorf("HIL item %s belongs to a run this session started with workflow_run: the user approves it in their own terminal (`monoagentcli hil approve %s`) or on the Human in Loop page", a.ID, a.ID)
	}
	res, err := rt.db.DB.ExecContext(ctx,
		`UPDATE hil_pending SET status='approved', edited_data=?, updated_at=CURRENT_TIMESTAMP
		 WHERE id=? AND status='pending' AND profile_id = ?`,
		string(edited), a.ID, profileOf(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("approve HIL item: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("HIL item %q not found or already resolved", a.ID)
	}
	_ = commsync.SetStatus(ctx, rt.db.DB, a.ID, commsync.Approved, commsync.Detail{Edited: a.Data})
	return map[string]string{"id": a.ID, "status": "approved"}, nil
}

func toolHilReject(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.ID == "" {
		return nil, fmt.Errorf("id is required")
	}
	rt, err := s.runtime()
	if err != nil {
		return nil, err
	}
	if err := operator.ItemRefusal(ctx, rt.db.DB, profileOf(ctx), a.ID); err != nil {
		return nil, err
	}
	res, err := rt.db.DB.ExecContext(ctx,
		`UPDATE hil_pending SET status='rejected', updated_at=CURRENT_TIMESTAMP
		 WHERE id=? AND status='pending' AND profile_id = ?`,
		a.ID, profileOf(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("reject HIL item: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("HIL item %q not found or already resolved", a.ID)
	}
	_ = commsync.SetStatus(ctx, rt.db.DB, a.ID, commsync.Rejected, commsync.Detail{})
	return map[string]string{"id": a.ID, "status": "rejected"}, nil
}

// ── docs tool ────────────────────────────────────────────────────────────────

func toolDocs(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
	var a struct {
		Topic string `json:"topic"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	if a.Topic == "" {
		topics := make([]string, 0, len(docsTopics))
		for t := range docsTopics {
			topics = append(topics, t)
		}
		sort.Strings(topics)
		return map[string]interface{}{
			"topics": topics,
			"hint":   "pass a topic to the docs tool for its content; `monoagentcli ref <topic>` covers the same ground in the CLI",
		}, nil
	}
	content, ok := docsTopics[a.Topic]
	if !ok {
		return nil, fmt.Errorf("unknown topic %q", a.Topic)
	}
	return map[string]string{"topic": a.Topic, "content": content}, nil
}

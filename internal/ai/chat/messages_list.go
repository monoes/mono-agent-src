package chat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/storage"
)

const (
	listMessagesDefault = 50
	listMessagesMax     = 200
	// listMessagesScan bounds how many messages one filtered list reads.
	listMessagesScan  = 5000
	listMessagesBatch = 200
	// messageSnippetRunes is how much of a body a list shows.
	messageSnippetRunes = 200
)

type messageSummary struct {
	ID         string `json:"id"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name,omitempty"`
	Source     string `json:"source"`
	Direction  string `json:"direction"`
	Sender     string `json:"sender,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Status     string `json:"status"`
	HilRef     string `json:"hil_ref,omitempty"`
	Unread     bool   `json:"unread,omitempty"`
	SentAt     string `json:"sent_at,omitempty"`
	CreatedAt  string `json:"created_at"`
	Snippet    string `json:"snippet,omitempty"`
}

type listMessagesArgs struct {
	PersonID  string `json:"person_id"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	Direction string `json:"direction"`
	Unread    bool   `json:"unread"`
	Search    string `json:"search"`
	Since     string `json:"since"`
	Limit     int    `json:"limit"`
	Offset    int    `json:"offset"`
}

// messageListParams are list_messages' filters, shared by the chat's tool
// definition and the MCP schema.
func messageListParams() map[string]interface{} {
	return map[string]interface{}{
		"person_id": strParam("Optional: limit to one person"),
		"source":    strParam("Optional: only this source, e.g. outlook, instagram"),
		"status":    strParam("Optional: only this status: sent, draft, pending_approval, approved, sending, rejected, failed or expired"),
		"direction": strParam("Optional: inbound or outbound"),
		"unread":    boolParam("Only inbound messages not marked read yet"),
		"search":    strParam("Optional: words to find (any case) in the subject, body, sender or person's name"),
		"since":     strParam("Optional: only messages sent at or after this date (2026-11-30) or RFC 3339 time"),
		"limit":     intParam("Max results (default 50, at most 200)"),
		"offset":    intParam("Skip this many matching messages (the next page)"),
	}
}

// MessageListParams is messageListParams for the MCP server's schema.
func MessageListParams() map[string]interface{} { return messageListParams() }

func parseSince(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("since %q must be a date (2026-11-30) or an RFC 3339 time", s)
}

func (mt *MonoagentTools) listMessagesPage(args string) (map[string]interface{}, error) {
	var a listMessagesArgs
	if args != "" {
		if err := json.Unmarshal([]byte(args), &a); err != nil {
			return nil, fmt.Errorf("invalid args: %w", err)
		}
	}
	since, err := parseSince(a.Since)
	if err != nil {
		return nil, err
	}
	if a.PersonID != "" {
		if err := mt.checkPersonOwnership(a.PersonID); err != nil {
			return nil, err
		}
	}
	limit := a.Limit
	if limit <= 0 {
		limit = listMessagesDefault
	}
	limit = min(limit, listMessagesMax)
	skip := max(a.Offset, 0)
	search := strings.ToLower(strings.TrimSpace(a.Search))
	matches := func(m *storage.PersonMessageWithPerson) bool {
		at := m.SentAt
		if at.IsZero() {
			at = m.CreatedAt
		}
		unread := m.Direction == "inbound" && m.ReadAt == nil
		return (a.Source == "" || m.Source == a.Source) &&
			(a.Status == "" || m.Status == a.Status) &&
			(a.Direction == "" || m.Direction == a.Direction) &&
			(!a.Unread || unread) &&
			(since.IsZero() || !at.Before(since)) &&
			(search == "" || slices.ContainsFunc([]string{m.Subject, m.Body, m.Sender, m.PersonFullName, m.PersonPlatformUsername},
				func(s string) bool { return strings.Contains(strings.ToLower(s), search) }))
	}

	db := &storage.Database{DB: mt.db}
	out := make([]messageSummary, 0)
	truncated := false
	for read := 0; ; read += listMessagesBatch {
		if read >= listMessagesScan {
			truncated = true
			break
		}
		batch, err := mt.messageBatch(db, a, listMessagesBatch, read)
		if err != nil {
			return nil, fmt.Errorf("query messages: %w", err)
		}
		for _, m := range batch {
			switch {
			case !matches(m):
			case skip > 0:
				skip--
			case len(out) == limit:
				truncated = true
			default:
				out = append(out, summarizeMessage(m))
			}
		}
		if truncated || len(batch) < listMessagesBatch {
			break
		}
	}
	return map[string]interface{}{"messages": out, "truncated": truncated}, nil
}

// messageBatch reads one page of the profile's messages, newest first, through
// the storage layer's own listings.
func (mt *MonoagentTools) messageBatch(db *storage.Database, a listMessagesArgs, limit, offset int) ([]*storage.PersonMessageWithPerson, error) {
	if a.PersonID == "" {
		return db.ListAllPersonMessagesByStatus(mt.ProfileID(), a.Source, a.Status, a.Unread, limit, offset)
	}
	msgs, err := db.ListPersonMessages(a.PersonID, a.Source, mt.ProfileID(), limit, offset)
	if err != nil {
		return nil, err
	}
	var name, username string
	_ = mt.db.QueryRow(`SELECT COALESCE(full_name,''), platform_username FROM people WHERE id = ? AND profile_id = ?`,
		a.PersonID, mt.ProfileID()).Scan(&name, &username)
	out := make([]*storage.PersonMessageWithPerson, len(msgs))
	for i, m := range msgs {
		out[i] = &storage.PersonMessageWithPerson{PersonMessage: *m, PersonFullName: name, PersonPlatformUsername: username}
	}
	return out, nil
}

func summarizeMessage(m *storage.PersonMessageWithPerson) messageSummary {
	s := messageSummary{
		ID: m.ID, PersonID: m.PersonID, PersonName: m.PersonFullName, Source: m.Source, Direction: m.Direction,
		Sender: m.Sender, Subject: m.Subject, Status: m.Status, HilRef: m.HilRef,
		Unread: m.Direction == "inbound" && m.ReadAt == nil, CreatedAt: formatMessageTime(m.CreatedAt),
		SentAt: formatMessageTime(m.SentAt),
	}
	if s.PersonName == "" {
		s.PersonName = m.PersonPlatformUsername
	}
	body := strings.Join(strings.Fields(m.Body), " ")
	if utf8.RuneCountInString(body) > messageSnippetRunes {
		body = string([]rune(body)[:messageSnippetRunes]) + "..."
	}
	s.Snippet = body
	return s
}

func formatMessageTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// messageAttachments are the files that came with a message, from its
// metadata: name, path on disk and size.
func messageAttachments(metadata string) []map[string]interface{} {
	var md struct {
		Attachments []struct {
			Filename    string `json:"filename"`
			Path        string `json:"path"`
			ContentType string `json:"content_type"`
			SizeBytes   int64  `json:"size_bytes"`
		} `json:"attachments"`
	}
	if json.Unmarshal([]byte(metadata), &md) != nil {
		return nil
	}
	var out []map[string]interface{}
	for _, a := range md.Attachments {
		out = append(out, map[string]interface{}{"filename": a.Filename, "path": a.Path, "content_type": a.ContentType, "size_bytes": a.SizeBytes})
	}
	return out
}

package peoplenodes

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/nodes/nodeprofile"
	"github.com/monoes/mono-agent/internal/peoplecontact"
	"github.com/monoes/mono-agent/internal/workflow"
)

const (
	// gmailImportDefaultMax is how many messages an import reads when
	// max_messages is not set.
	gmailImportDefaultMax = 500
	// gmailImportHardMax caps max_messages.
	gmailImportHardMax = 5000
)

// ImportGmailContactsNode turns the senders of a Gmail account's mail into
// People contacts of the run's profile (ImportGmailContacts). `people
// import-gmail` runs this node.
// Type: "people.import_gmail_contacts"
type ImportGmailContactsNode struct{}

func (n *ImportGmailContactsNode) Type() string { return "people.import_gmail_contacts" }

func (n *ImportGmailContactsNode) Execute(
	ctx context.Context,
	input workflow.NodeInput,
	config map[string]interface{},
) ([]workflow.NodeOutput, error) {
	const nodeType = "people.import_gmail_contacts"
	if globalPeopleDB == nil {
		return nil, fmt.Errorf("%s: database not available", nodeType)
	}
	profileID, err := nodeprofile.Require(ctx, nodeType, config)
	if err != nil {
		return nil, err
	}
	token, _ := config["access_token"].(string)
	if token == "" {
		return nil, fmt.Errorf("%s: access_token is required (set credential_id to a Gmail connection)", nodeType)
	}
	cred, _ := config["credential"].(map[string]interface{})
	if err := connections.CheckCredentialScopes(cred, "gmail"); err != nil {
		return nil, fmt.Errorf("%s: %w", nodeType, err)
	}
	max, capped, err := gmailImportMax(config["max_messages"])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", nodeType, err)
	}
	query, _ := config["query"].(string)
	label, _ := config["label"].(string)
	rep, err := ImportGmailContacts(ctx, globalPeopleDB, profileID, GmailImportOptions{
		AccessToken: token,
		Query:       strings.TrimSpace(query),
		Label:       strings.TrimSpace(label),
		MaxMessages: max,
		DryRun:      configBool(config["dry_run"]),
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", nodeType, err)
	}

	items := make([]workflow.Item, 0, len(rep.Senders))
	for _, s := range rep.Senders {
		last := ""
		if !s.LastMessageAt.IsZero() {
			last = s.LastMessageAt.Format(time.RFC3339)
		}
		items = append(items, workflow.NewItem(map[string]interface{}{
			"person_id":       s.PersonID,
			"email":           s.Email,
			"name":            s.Name,
			"action":          s.Action,
			"reason":          s.Reason,
			"thread_count":    s.ThreadCount,
			"message_count":   s.MessageCount,
			"last_message_at": last,
		}))
	}
	summary := map[string]interface{}{
		"messages_read": rep.MessagesRead,
		"senders":       len(rep.Senders),
		"created":       rep.Created,
		"merged":        rep.Merged,
		"skipped":       rep.Skipped,
		"no_sender":     rep.NoSender,
		"dry_run":       rep.DryRun,
		"max_messages":  max,
		// The max_messages asked for was over the 5000 cap.
		"max_messages_capped": capped,
	}
	return []workflow.NodeOutput{
		{Handle: "main", Items: items},
		{Handle: "summary", Items: []workflow.Item{workflow.NewItem(summary)}},
	}, nil
}

// gmailImportMax reads max_messages: unset or 0 is the default, more than
// gmailImportHardMax is capped (capped true), a negative or non-number is an
// error.
func gmailImportMax(v interface{}) (max int, capped bool, err error) {
	switch t := v.(type) {
	case nil:
	case float64:
		max = int(t)
	case int:
		max = t
	case int64:
		max = int(t)
	case string:
		if s := strings.TrimSpace(t); s != "" {
			if max, err = strconv.Atoi(s); err != nil {
				return 0, false, fmt.Errorf("max_messages %q is not a number", t)
			}
		}
	default:
		return 0, false, fmt.Errorf("max_messages %v is not a number", v)
	}
	switch {
	case max < 0:
		return 0, false, fmt.Errorf("max_messages must not be negative")
	case max == 0:
		max = gmailImportDefaultMax
	case max > gmailImportHardMax:
		return gmailImportHardMax, true, nil
	}
	return max, false, nil
}

func configBool(v interface{}) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(t))
		return b
	}
	return false
}

// GmailImportOptions is what ImportGmailContacts reads.
type GmailImportOptions struct {
	AccessToken  string
	Query, Label string
	MaxMessages  int
	DryRun       bool
}

// GmailImportSender is one sender of an import and what was done with it.
type GmailImportSender struct {
	PersonID, Email, Name string
	// Action is "created", "merged" or "skipped" (Reason says why).
	Action, Reason            string
	ThreadCount, MessageCount int
	LastMessageAt             time.Time
}

// GmailImportReport is the outcome of ImportGmailContacts.
type GmailImportReport struct {
	MessagesRead             int
	Senders                  []GmailImportSender
	Created, Merged, Skipped int
	// NoSender counts messages whose From header held no address.
	NoSender int
	DryRun   bool
}

// ImportGmailContacts reads the senders of the messages opts selects and
// makes each a contact of profileID: merged into the person already holding
// the address, or created as a generic contact. Everything is read before
// anything is written, and the writes are one transaction, so a failed or
// cancelled import changes nothing. A dry run writes nothing.
func ImportGmailContacts(ctx context.Context, db *sql.DB, profileID string, opts GmailImportOptions) (*GmailImportReport, error) {
	c := gmailClient{base: gmailImportBase(), token: opts.AccessToken}
	self, err := c.selfAddress(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading the account's own address: %w", err)
	}
	self = peoplecontact.NormalizeEmail(self)
	labelID := ""
	if opts.Label != "" {
		if labelID, err = c.labelID(ctx, opts.Label); err != nil {
			return nil, err
		}
	}
	refs, err := c.listMessages(ctx, opts.Query, labelID, opts.MaxMessages)
	if err != nil {
		return nil, err
	}
	headers, err := c.readHeaders(ctx, refs)
	if err != nil {
		return nil, err
	}
	rep := &GmailImportReport{MessagesRead: len(headers), DryRun: opts.DryRun}
	senders, noSender := groupSenders(headers)
	rep.NoSender = noSender
	if err := writeGmailSenders(ctx, db, profileID, self, senders, opts.DryRun); err != nil {
		return nil, err
	}
	for _, s := range senders {
		switch s.Action {
		case "created":
			rep.Created++
		case "merged":
			rep.Merged++
		default:
			rep.Skipped++
		}
		rep.Senders = append(rep.Senders, s.GmailImportSender)
	}
	return rep, nil
}

// gmailSenderAgg is one sender while its messages are counted.
type gmailSenderAgg struct {
	GmailImportSender
	threads map[string]bool
}

// groupSenders groups messages by normalized sender address, in the order
// the senders first appear (the listing is newest first). The display name
// is the first one a sender's messages carry.
func groupSenders(headers []gmailHeaders) (senders []*gmailSenderAgg, noSender int) {
	by := map[string]*gmailSenderAgg{}
	for _, h := range headers {
		name, addr := parseFrom(h.From)
		addr = peoplecontact.NormalizeEmail(addr)
		if addr == "" {
			noSender++
			continue
		}
		s := by[addr]
		if s == nil {
			s = &gmailSenderAgg{GmailImportSender: GmailImportSender{Email: addr}, threads: map[string]bool{}}
			by[addr] = s
			senders = append(senders, s)
		}
		if s.Name == "" {
			s.Name = name
		}
		s.MessageCount++
		if h.ThreadID != "" && !s.threads[h.ThreadID] {
			s.threads[h.ThreadID] = true
			s.ThreadCount++
		}
		if h.At.After(s.LastMessageAt) {
			s.LastMessageAt = h.At
		}
	}
	return senders, noSender
}

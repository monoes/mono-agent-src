package hilsend

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/donotcontact"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// A suppressed person (people.suppressed, or consent withdrawn; #1929) is
// never contacted. Guard asks here for every send, whoever runs it and
// before any approval is verified, so an approved card for someone
// suppressed since is refused too:
//
//   - a send to one destination (an email with its to, cc and bcc, a
//     message, an SMS) that reaches a suppressed person is refused whole,
//     with a permanent error the engine's on_error handles per item;
//   - a browser node's target list is refused only when every target is
//     suppressed; otherwise the node drops the suppressed targets itself
//     (DropSuppressedTargets) and an agent gets no card for them.

// suppression checks the recipients of one send in its profile's People.
type suppression struct {
	ctx      context.Context
	db       *sql.DB
	profile  string
	nodeType string
	t        target
	// noProfile: there is People but no profile to ask in, so no one can
	// be cleared and the send is refused.
	noProfile error
}

// newSuppression is nil when there is no database to ask: no People, no one
// marked.
func newSuppression(ctx context.Context, nodeType string, t target) *suppression {
	db := vault.DBFromContext(ctx)
	if db == nil {
		return nil
	}
	profile, err := vault.ProfileIDFromContext(ctx)
	return &suppression{ctx: ctx, db: db, profile: profile, nodeType: workflow.CanonicalNodeType(nodeType), t: t, noProfile: err}
}

func (s *suppression) platform() string {
	if s.t.channel != "" {
		return s.t.channel
	}
	return PlatformOf(s.nodeType)
}

// refuse is the error of a send that reaches a suppressed person, or nil.
// A lookup that fails refuses too: an unknown answer is not a yes.
func (s *suppression) refuse(config map[string]interface{}, in workflow.NodeInput) error {
	if s.t.action == ActionPost || s.t.action == ActionPublish {
		// A post or an article reaches a channel or the public, no one person.
		return nil
	}
	if s.noProfile != nil {
		return workflow.Permanent(fmt.Errorf("not sent: who may be contacted can't be checked without a profile: %w", s.noProfile))
	}
	var blocks []*donotcontact.Block
	add := func(b *donotcontact.Block, err error) error {
		if err != nil {
			return err
		}
		if b != nil {
			blocks = append(blocks, b)
		}
		return nil
	}
	if s.t.social {
		targets := socialTargets(config, in)
		blocked := 0
		for _, ref := range targets {
			b, err := s.target(ref)
			if err != nil {
				return workflow.Permanent(err)
			}
			if b != nil {
				blocked++
				blocks = append(blocks, b)
			}
		}
		// A list with someone left to reach runs; the node drops the rest.
		if blocked < len(targets) {
			blocks = nil
		}
		if u := str(config["targetUsername"]); u != "" {
			if err := add(donotcontact.Handle(s.ctx, s.db, s.profile, s.platform(), u)); err != nil {
				return workflow.Permanent(err)
			}
		}
	} else {
		configs := []map[string]interface{}{config}
		if len(s.t.perItem) > 0 {
			configs = configs[:0]
			for _, o := range splitPerItem(s.t, config, in) {
				configs = append(configs, o.config)
			}
		}
		for _, c := range configs {
			bs, err := s.ofConfig(c)
			if err != nil {
				return workflow.Permanent(err)
			}
			blocks = append(blocks, bs...)
		}
	}
	if err := donotcontact.Refusal(blocks); err != nil {
		return workflow.Permanent(err)
	}
	return nil
}

// ofConfig is every suppressed person one send's config reaches.
func (s *suppression) ofConfig(config map[string]interface{}) ([]*donotcontact.Block, error) {
	var blocks []*donotcontact.Block
	add := func(b *donotcontact.Block, err error) error {
		if b != nil {
			blocks = append(blocks, b)
		}
		return err
	}
	keys := append(append([]string{}, s.t.to...), toKeys...)
	if s.t.action == ActionEmail {
		keys = append(keys, "cc", "bcc")
		// A reply or a draft goes to the people of a message the config
		// names only by its id: the person it was synced to.
		switch opOf(config) {
		case "reply", "create_reply", "send_draft":
			if err := add(donotcontact.Message(s.ctx, s.db, s.profile, str(config["message_id"]))); err != nil {
				return nil, err
			}
		}
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		for _, v := range list(valueAt(config, k)) {
			if err := s.value(v, add); err != nil {
				return nil, err
			}
		}
	}
	return blocks, nil
}

// value checks one recipient value: each address in it, a phone number,
// and a handle on the send's platform.
func (s *suppression) value(v string, add func(*donotcontact.Block, error) error) error {
	if addrs := donotcontact.Addresses(v); len(addrs) > 0 {
		for _, a := range addrs {
			if err := add(donotcontact.Address(s.ctx, s.db, s.profile, a)); err != nil {
				return err
			}
		}
		return nil
	}
	if s.t.action == ActionEmail {
		return nil
	}
	if strings.HasPrefix(v, "+") || s.nodeType == "comm.twilio" || s.nodeType == "comm.whatsapp" {
		if err := add(donotcontact.Phone(s.ctx, s.db, s.profile, strings.TrimPrefix(v, "whatsapp:"))); err != nil {
			return err
		}
	}
	if err := add(donotcontact.Handle(s.ctx, s.db, s.profile, s.platform(), v)); err != nil {
		return err
	}
	if s.nodeType == "comm.telegram" {
		// A chat id is also the id a person's Telegram record stores, which
		// need not be their username.
		return add(donotcontact.ExternalID(s.ctx, s.db, s.profile, s.platform(), v))
	}
	return nil
}

// target is the block of one browser-node target (a profile URL, a username
// or a record naming a person), or nil.
func (s *suppression) target(ref interface{}) (*donotcontact.Block, error) {
	switch r := ref.(type) {
	case string:
		return s.ref(r)
	case map[string]interface{}:
		if b, err := donotcontact.Person(s.ctx, s.db, firstStr(r, "personId", "person_id")); b != nil || err != nil {
			return b, err
		}
		for _, k := range []string{"profileUrl", "profile_url", "url", "href", "username", "handle", "email"} {
			if b, err := s.ref(str(r[k])); b != nil || err != nil {
				return b, err
			}
		}
	}
	return nil, nil
}

func (s *suppression) ref(v string) (*donotcontact.Block, error) {
	if v == "" {
		return nil, nil
	}
	if a := donotcontact.Addresses(v); len(a) == 1 && a[0] == strings.TrimSpace(v) {
		return donotcontact.Address(s.ctx, s.db, s.profile, v)
	}
	return donotcontact.Handle(s.ctx, s.db, s.profile, s.platform(), v)
}

// recipient is the block of an agent's card recipient, or nil.
func (s *suppression) recipient(r Recipient) (*donotcontact.Block, error) {
	if r.Label {
		return nil, nil
	}
	if b, err := donotcontact.Person(s.ctx, s.db, r.PersonID); b != nil || err != nil {
		return b, err
	}
	return s.ref(firstNonEmpty(r.ProfileURL, r.Name))
}

// socialTargets is the target list a browser node acts on, as BrowserNode
// reads it: config "targets", else "selectedListItems", else (as the cards
// split them) the input items.
func socialTargets(config map[string]interface{}, in workflow.NodeInput) []interface{} {
	for _, k := range []string{"targets", "selectedListItems"} {
		if l, ok := config[k].([]interface{}); ok && len(l) > 0 {
			return l
		}
		if l := list(config[k]); len(l) > 0 {
			out := make([]interface{}, len(l))
			for i, v := range l {
				out[i] = v
			}
			return out
		}
	}
	out := make([]interface{}, 0, len(in.Items))
	for _, it := range in.Items {
		out = append(out, it.JSON)
	}
	return out
}

// Skipped is a browser-node target left out because its person must not be
// contacted.
type Skipped struct {
	Target interface{}
	Reason string
}

// DropSuppressedTargets is the targets of a browser node of nodeType
// without the ones a suppressed person stands behind, and those, with why.
// A node type that sends nothing keeps every target. A failed lookup is an
// error: the node then sends nothing.
func DropSuppressedTargets(ctx context.Context, nodeType string, config map[string]interface{}, targets []interface{}) ([]interface{}, []Skipped, error) {
	t, ok := classify(nodeType, config)
	if !ok || !t.social || t.action == ActionPost || t.action == ActionPublish {
		return targets, nil, nil
	}
	s := newSuppression(ctx, nodeType, t)
	if s == nil {
		return targets, nil, nil
	}
	if s.noProfile != nil {
		return nil, nil, fmt.Errorf("who may be contacted can't be checked without a profile: %w", s.noProfile)
	}
	kept := make([]interface{}, 0, len(targets))
	var skipped []Skipped
	for _, ref := range targets {
		b, err := s.target(ref)
		if err != nil {
			return nil, nil, err
		}
		if b != nil {
			skipped = append(skipped, Skipped{Target: ref, Reason: b.Error()})
			continue
		}
		kept = append(kept, ref)
	}
	return kept, skipped, nil
}

// dropBlocked leaves out of an agent's cards the browser-node targets a
// suppressed person stands behind, and reports each as an item that says it
// was not sent. When no card is left, the send is refused.
func (s *suppression) dropBlocked(prepared []prepared) ([]prepared, []workflow.Item, error) {
	if s == nil || !s.t.social {
		return prepared, nil, nil
	}
	kept := prepared[:0:0]
	var items []workflow.Item
	var blocks []*donotcontact.Block
	for _, p := range prepared {
		b, err := s.recipient(p.payload.Recipient)
		if err != nil {
			return nil, nil, workflow.Permanent(err)
		}
		if b == nil {
			kept = append(kept, p)
			continue
		}
		blocks = append(blocks, b)
		items = append(items, workflow.NewItem(map[string]interface{}{
			"success": false, "skipped": true, "status": "not sent", "recipient": p.payload.Recipient.Name,
			"message": "Not sent: " + b.Error() + ".",
		}))
	}
	if len(kept) == 0 && len(blocks) > 0 {
		return nil, nil, workflow.Permanent(donotcontact.Refusal(blocks))
	}
	return kept, items, nil
}

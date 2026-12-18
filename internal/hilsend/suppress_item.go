package hilsend

import (
	"context"
	"fmt"

	"github.com/monoes/mono-agent/internal/donotcontact"
)

// itemRefKeys are where an item a browser node found while running (a
// conversation of the inbox, a post of a keyword search) names the person it
// reaches. "url" and "href" are left out: on a found item they are the
// conversation's or the post's address, not a person's.
var itemRefKeys = []string{"profileUrl", "profile_url", "authorUrl", "author_url", "username", "handle", "email", "author", "authorUsername", "author_username"}

// itemNameKeys hold only a display name.
var itemNameKeys = []string{"name", "full_name", "fullName", "authorName", "author_name"}

// SuppressedItem is why a person must not be contacted through one item a
// browser node of nodeType found while running (auto_reply_dms and the
// keyword engagement nodes choose their targets as they go, so there is no
// list to filter beforehand), or "" when they may be. A node type that sends
// nothing, or no database to ask, never blocks; a failed lookup is an error,
// and the node then sends nothing.
func SuppressedItem(ctx context.Context, nodeType string, config map[string]interface{}, item interface{}) (string, error) {
	t, ok := classify(nodeType, config)
	if !ok || !t.social || t.action == ActionPost || t.action == ActionPublish {
		return "", nil
	}
	s := newSuppression(ctx, nodeType, t)
	if s == nil {
		return "", nil
	}
	if s.noProfile != nil {
		return "", fmt.Errorf("who may be contacted can't be checked without a profile: %w", s.noProfile)
	}
	b, err := s.found(item)
	if err != nil || b == nil {
		return "", err
	}
	return b.Error(), nil
}

// found is the block of the person a found item reaches, or nil.
func (s *suppression) found(item interface{}) (*donotcontact.Block, error) {
	m, ok := item.(map[string]interface{})
	if !ok {
		return s.target(item)
	}
	if b, err := donotcontact.Person(s.ctx, s.db, firstStr(m, "personId", "person_id")); b != nil || err != nil {
		return b, err
	}
	for _, k := range itemRefKeys {
		if b, err := s.ref(str(m[k])); b != nil || err != nil {
			return b, err
		}
	}
	for _, k := range itemNameKeys {
		if b, err := donotcontact.Name(s.ctx, s.db, s.profile, s.platform(), str(m[k])); b != nil || err != nil {
			return b, err
		}
	}
	return nil, nil
}

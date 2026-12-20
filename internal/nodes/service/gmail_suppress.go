package service

import (
	"context"
	"fmt"
	"net/url"

	"github.com/monoes/mono-agent/internal/donotcontact"
	"github.com/monoes/mono-agent/internal/vault"
	"github.com/monoes/mono-agent/internal/workflow"
)

// A Gmail reply and a Gmail draft send go to recipients the config does not
// name (the original message's, the draft's), so the send guard
// (internal/hilsend) cannot see them. The node checks them here, once it
// knows them, against the run's People: a suppressed person (#1929) is
// never written to.

// refuseSuppressedAddresses is the refusal of a send to any of addrs (each
// may hold several, "Ada <a@x>, b@y") whose person must not be contacted,
// or nil. Without a database there is no People to ask.
func refuseSuppressedAddresses(ctx context.Context, addrs ...string) error {
	db := vault.DBFromContext(ctx)
	if db == nil {
		return nil
	}
	profile, err := vault.ProfileIDFromContext(ctx)
	if err != nil {
		return workflow.Permanent(fmt.Errorf("not sent: who may be contacted can't be checked without a profile: %w", err))
	}
	var blocks []*donotcontact.Block
	for _, s := range addrs {
		for _, a := range donotcontact.Addresses(s) {
			b, err := donotcontact.Address(ctx, db, profile, a)
			if err != nil {
				return workflow.Permanent(fmt.Errorf("checking who may be contacted: %w", err))
			}
			if b != nil {
				blocks = append(blocks, b)
			}
		}
	}
	if err := donotcontact.Refusal(blocks); err != nil {
		return workflow.Permanent(err)
	}
	return nil
}

// gmailCheckDraftRecipients reads a draft's To, Cc and Bcc and refuses the
// send when one of them must not be contacted. Without a database it reads
// nothing.
func gmailCheckDraftRecipients(ctx context.Context, accessToken, draftID string) error {
	if vault.DBFromContext(ctx) == nil {
		return nil
	}
	// drafts.get takes only format; metadata carries every header.
	draft, err := gmailRequest(ctx, "GET", gmailBaseURL+"/drafts/"+url.PathEscape(draftID)+"?format=metadata", accessToken, nil)
	if err != nil {
		return fmt.Errorf("reading the draft's recipients: %w", err)
	}
	msg, _ := draft["message"].(map[string]interface{})
	payload, _ := msg["payload"].(map[string]interface{})
	return refuseSuppressedAddresses(ctx, gmailHeaderValue(payload, "To"), gmailHeaderValue(payload, "Cc"), gmailHeaderValue(payload, "Bcc"))
}

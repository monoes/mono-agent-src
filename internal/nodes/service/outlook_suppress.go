package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/monoes/mono-agent/internal/vault"
)

// An Outlook reply and a draft send go to recipients the config does not
// name (the original message's, the draft's), so the send guard
// (internal/hilsend) cannot see them. As for Gmail (gmail_suppress.go), the
// node reads them from Graph and refuses a send that reaches a suppressed
// person (#1929). Without a database there is no People to ask, and
// nothing is read.

// outlookCheckDraftRecipients reads a draft's To, Cc and Bcc and refuses
// the send when one of them must not be contacted.
func outlookCheckDraftRecipients(ctx context.Context, accessToken, draftID string) error {
	return outlookCheckMessageRecipients(ctx, accessToken, draftID,
		[]string{"toRecipients", "ccRecipients", "bccRecipients"})
}

// outlookCheckReplyRecipients refuses a reply that reaches a suppressed
// person: the original's sender and Reply-To (Graph replies to Reply-To
// when the original has one), with reply-all also its To and Cc, and any
// to, cc or bcc the config adds.
func outlookCheckReplyRecipients(ctx context.Context, accessToken, messageID string, replyAll bool, config map[string]interface{}) error {
	fields := []string{"from", "replyTo"}
	if replyAll {
		fields = append(fields, "toRecipients", "ccRecipients")
	}
	return outlookCheckMessageRecipients(ctx, accessToken, messageID, fields,
		strVal(config, "to"), strVal(config, "cc"), strVal(config, "bcc"))
}

// outlookCheckMessageRecipients reads the given recipient fields of a
// message and refuses when any address in them, or in extra, must not be
// contacted.
func outlookCheckMessageRecipients(ctx context.Context, accessToken, messageID string, fields []string, extra ...string) error {
	if vault.DBFromContext(ctx) == nil {
		return nil
	}
	data, err := outlookGraphRequest(ctx, "GET", outlookMessageURL(messageID, "")+"?$select="+strings.Join(fields, ","), accessToken, nil)
	if err != nil {
		return fmt.Errorf("reading the message's recipients: %w", err)
	}
	addrs := append([]string{}, extra...)
	for _, f := range fields {
		addrs = append(addrs, outlookRecipientAddresses(data[f])...)
	}
	return refuseSuppressedAddresses(ctx, addrs...)
}

// outlookRecipientAddresses is the addresses of a Graph recipient value:
// one {"emailAddress":{"address":...}} object ("from") or a list of them.
func outlookRecipientAddresses(v interface{}) []string {
	list, ok := v.([]interface{})
	if !ok {
		list = []interface{}{v}
	}
	var out []string
	for _, r := range list {
		rm, _ := r.(map[string]interface{})
		ea, _ := rm["emailAddress"].(map[string]interface{})
		if addr, _ := ea["address"].(string); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}

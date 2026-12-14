package service

import (
	"context"
	"fmt"
)

// Gmail helpers for node packages outside this one
// (people.import_gmail_contacts), so they share the request, header and
// address handling of service.gmail instead of keeping copies.

// GmailHTTPError is a Gmail API answer outside 2xx.
type GmailHTTPError struct {
	Status int
	Body   string
}

func (e *GmailHTTPError) Error() string {
	return fmt.Sprintf("gmail HTTP %d: %s", e.Status, e.Body)
}

// GmailAPIBase is the Gmail REST base of the authenticated user.
func GmailAPIBase() string { return gmailBaseURL }

// GmailRequest makes an authenticated request to the Gmail API: a non-2xx
// answer is a *GmailHTTPError.
func GmailRequest(ctx context.Context, method, url, accessToken string, body interface{}) (map[string]interface{}, error) {
	return gmailRequest(ctx, method, url, accessToken, body)
}

// GmailHeaderValue looks up a header by name (case-insensitive) in a
// message's payload.headers array.
func GmailHeaderValue(payload map[string]interface{}, name string) string {
	return gmailHeaderValue(payload, name)
}

// GmailBareAddress extracts the bare address from a "Name <addr>" or "addr" entry.
func GmailBareAddress(entry string) string { return gmailBareAddress(entry) }

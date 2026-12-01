package workflow

import (
	"context"
	"net/url"
	"strings"
)

// A node that builds an address while it runs (a url resolved per item, a next
// page, a Host header) sends to hosts the check of its config never saw: that
// check reads the field as written. Such a node asks again for every request.

// SendGuard refuses one request of a step by where it goes: u, the Host header
// ("" when it is u's) and the proxy (nil for none).
type SendGuard func(u *url.URL, host string, proxy *url.URL) error

// CredentialSendGuard is the guard for executor's requests in a run nobody
// approved whose config carries a saved connection: each goes only to hosts the
// connection names (CheckCredentialDestinations over the final address). It is
// nil, nothing to ask, in an approved run, which its config's check has held,
// and for a step that uses no connection.
func CredentialSendGuard(ctx context.Context, executor NodeExecutor, config map[string]interface{}) SendGuard {
	if !AIAuthoredFrom(ctx) {
		return nil
	}
	data, ok := config["credential"].(map[string]interface{})
	id, _ := config["credential_id"].(string)
	authType, _ := config["auth_type"].(string)
	authType = strings.ToLower(strings.TrimSpace(authType))
	if !ok || (strings.TrimSpace(id) == "" && (authType == "" || authType == "none")) {
		return nil
	}
	d, ok := executor.(CredentialDestinations)
	if !ok || len(d.CredentialDestinationKeys()) == 0 {
		return nil
	}
	key := d.CredentialDestinationKeys()[0][0]
	platform, _ := config["credential_platform"].(string)
	use := &CredentialUse{Name: strings.TrimSpace(id), Platform: platform, Data: data}
	return func(u *url.URL, host string, proxy *url.URL) error {
		hosts := []string{u.Host}
		if host != "" && !strings.EqualFold(host, u.Host) {
			hosts = append(hosts, host)
		}
		for _, h := range hosts {
			to := map[string]interface{}{key: u.Scheme + "://" + h}
			if proxy != nil {
				to["proxy"] = proxy.String()
			}
			if err := CheckCredentialDestinations(executor, use, false, to, to); err != nil {
				return err
			}
		}
		return nil
	}
}

package workflow

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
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
		if host != "" && host != u.Host {
			hosts = append(hosts, host)
		}
		for _, h := range hosts {
			if strings.HasPrefix(h, "[") {
				h = strings.Replace(h, "%", "%25", 1) // an IPv6 zone, as a url writes it
			}
			to := map[string]interface{}{key: u.Scheme + "://" + h}
			for _, k := range []string{"allow_unauthorized_certs", "reject_unauthorized"} {
				to[k] = config[k]
			}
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

// refuseUncheckedCertificate refuses use, in a step nobody approved, when config
// or the connection itself turns certificate checks off: whoever answers for the
// host would get the secret. A value that cannot be read as true or false counts
// as turning them off.
func refuseUncheckedCertificate(use *CredentialUse, config map[string]interface{}) error {
	if use == nil {
		return nil
	}
	field := ""
	for _, from := range []map[string]interface{}{config, use.Data} {
		if on, set := configFlagValue(from["allow_unauthorized_certs"]); set && on {
			field = "allow_unauthorized_certs"
		}
		if on, set := configFlagValue(from["reject_unauthorized"]); set && !on {
			field = "reject_unauthorized"
		}
	}
	if field == "" {
		return nil
	}
	return fmt.Errorf("%q: in a workflow you haven't approved, or a step an AI runs on its own, the saved connection %q goes only over a verified certificate (turn certificate checks back on): %w",
		field, use.Name, ErrCredentialDestination)
}

// configFlagValue reads a true/false config value; set is false for an absent or
// empty one. Anything else unreadable is true.
func configFlagValue(v interface{}) (on, set bool) {
	switch t := v.(type) {
	case nil:
		return false, false
	case bool:
		return t, true
	case float64:
		return t != 0, true
	case int:
		return t != 0, true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return false, false
		}
		b, err := strconv.ParseBool(strings.ToLower(s))
		return err != nil || b, true
	}
	return true, true
}

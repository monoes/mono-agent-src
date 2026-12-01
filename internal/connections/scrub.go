package connections

import (
	"errors"
	"slices"
	"strings"
)

// SecretValues is every string value in c's data, at any depth: what no error
// about the connection may carry.
func (c Connection) SecretValues() []string {
	var out []string
	var walk func(v interface{})
	walk = func(v interface{}) {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case map[string]interface{}:
			for _, e := range x {
				walk(e)
			}
		case []interface{}:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(c.Data)
	return out
}

// Scrub returns err with every value in secrets (6 characters or more, so a
// short value does not blank out ordinary words) replaced, longest first.
func Scrub(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	ordered := slices.Clone(secrets)
	slices.SortFunc(ordered, func(a, b string) int { return len(b) - len(a) })
	msg := err.Error()
	for _, s := range ordered {
		if len(s) >= 6 {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	if msg == err.Error() {
		return err
	}
	return errors.New(msg)
}

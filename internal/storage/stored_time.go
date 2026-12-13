package storage

import (
	"strings"
	"time"
)

// storedTimeLayouts are the forms a time column such as people.consent_at may
// hold: the driver's text of a time.Time, RFC 3339, the forms SQLite's date
// functions write, and a bare date.
var storedTimeLayouts = []string{
	"2006-01-02 15:04:05.999999999 -0700 MST",
	time.RFC3339Nano,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04",
	"2006-01-02T15:04",
	"2006-01-02",
}

// ParseStoredTime reads a time as it is stored or typed (see
// storedTimeLayouts) in UTC; ok is false for anything else.
func ParseStoredTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, " m="); i > 0 { // a time.Time's monotonic reading
		s = s[:i]
	}
	for _, layout := range storedTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// NullStoredTime scans a time column whatever the row holds: a time, text in
// one of the forms ParseStoredTime reads, or NULL. Text that is not a time
// reads as unset rather than failing the scan, so one odd row never breaks a
// listing.
type NullStoredTime struct {
	Time  time.Time
	Valid bool
}

// Scan implements sql.Scanner.
func (n *NullStoredTime) Scan(v any) error {
	n.Time, n.Valid = time.Time{}, false
	switch x := v.(type) {
	case time.Time:
		n.Time, n.Valid = x.UTC(), true
	case string:
		n.Time, n.Valid = ParseStoredTime(x)
	case []byte:
		n.Time, n.Valid = ParseStoredTime(string(x))
	case int64:
		n.Time, n.Valid = time.Unix(x, 0).UTC(), true
	}
	return nil
}

// Ptr is the time, or nil when unset.
func (n NullStoredTime) Ptr() *time.Time {
	if !n.Valid {
		return nil
	}
	t := n.Time
	return &t
}

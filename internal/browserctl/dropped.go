package browserctl

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// A script can submit one form several times with different values (a loop over
// a list). The form holds only what it holds now, so only that can be sent
// once approved: the attempts it no longer holds get no item, and are named.

// DroppedSubmit is a held attempt with no item. Its text is the page's (the
// guard masks sensitive values), cut to maxDroppedFields fields of
// maxDroppedValue characters.
type DroppedSubmit struct {
	URL    string      `json:"url"`
	Action string      `json:"action"`
	Fields []FormField `json:"fields"`
}

const (
	maxDroppedFields = 20
	maxDroppedValue  = 80
	maxDroppedListed = 10 // in an error's text; the list itself names all
)

func droppedOf(b blockedEntry) DroppedSubmit {
	cut := func(s string) string {
		if r := []rune(s); len(r) > maxDroppedValue {
			return string(r[:maxDroppedValue]) + "…"
		}
		return s
	}
	d := DroppedSubmit{URL: b.URL, Action: b.Form.Action, Fields: []FormField{}}
	for _, f := range b.Form.Fields[:min(len(b.Form.Fields), maxDroppedFields)] {
		d.Fields = append(d.Fields, FormField{Name: cut(f.Name), Type: f.Type, Value: cut(f.Value)})
	}
	return d
}

// droppedText names dropped attempts for an error message.
func droppedText(d []DroppedSubmit) string {
	var each []string
	for _, a := range d[:min(len(d), maxDroppedListed)] {
		var values []string
		for _, f := range a.Fields {
			values = append(values, f.Name+"="+f.Value)
		}
		each = append(each, "["+strings.Join(values, " ")+"]")
	}
	if more := len(d) - len(each); more > 0 {
		each = append(each, fmt.Sprintf("and %d more", more))
	}
	return fmt.Sprintf("NOT held and not sent, because the form no longer holds what was submitted (%d, page text): %s", len(d), strings.Join(each, " "))
}

// holdAll records the guard's new records as items and returns them as one
// *AwaitingApproval (nil for none): an item for each attempt the form can still
// send, shared by identical ones.
func (s *Session) holdAll(ctx context.Context, db *sql.DB, records []blockedEntry) (*AwaitingApproval, error) {
	var first *AwaitingApproval
	var dropped []DroppedSubmit
	drop := func(b blockedEntry) { dropped = append(dropped, droppedOf(b)) }
	for i, b := range records {
		if replaced(b, records[i+1:]) {
			drop(b)
			continue
		}
		it, err := s.hold(ctx, db, b.URL, b.Form, "guard", b.Seq, b.FrameID)
		if err != nil {
			return nil, err
		}
		// The card shows the form as it is now, which may no longer be what
		// was submitted (the page reset it).
		if it.FormDigest != "" && !stillHolds(it.Form.Fields, b.Form.Fields) {
			drop(b)
		}
		switch {
		case first == nil:
			first = &AwaitingApproval{HILID: it.ID, Origin: it.Origin, URL: it.URL, Via: "guard", Profile: s.profile}
		case it.ID != first.HILID && !slices.Contains(first.Also, it.ID):
			first.Also = append(first.Also, it.ID)
		}
	}
	if first != nil {
		first.Dropped = dropped
	}
	return first, nil
}

// replaced reports that a later attempt of the same form, in the top frame,
// held other values: b's are gone from the form. (A frame's items are never
// sent, and show what was recorded.)
func replaced(b blockedEntry, later []blockedEntry) bool {
	return b.FrameID == 0 && slices.ContainsFunc(later, func(n blockedEntry) bool {
		return n.FrameID == 0 && n.Form.Selector == b.Form.Selector &&
			(n.Form.State != b.Form.State || !slices.Equal(n.Form.Fields, b.Form.Fields))
	})
}

// stillHolds reports whether the form as read now (shown, values cut at 200
// characters) holds every typed value the guard recorded. Values either side
// masks are not compared.
func stillHolds(shown, recorded []FormField) bool {
	for _, r := range recorded {
		switch r.Type {
		case "text", "textarea", "email", "search", "url", "tel", "number":
		default:
			continue
		}
		if r.Name == "" || strings.Contains(r.Value, "•••") {
			continue
		}
		if !slices.ContainsFunc(shown, func(f FormField) bool {
			cut, long := strings.CutSuffix(f.Value, "…")
			return f.Name == r.Name && (f.Value == r.Value || f.Value == "•••" || (long && strings.HasPrefix(r.Value, cut)))
		}) {
			return false
		}
	}
	return true
}

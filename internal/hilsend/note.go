package hilsend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/secrets"
)

// MaxNoteRunes bounds the note of a rejection.
const MaxNoteRunes = 2000

var (
	// ErrNoteTooLong: a rejection's note over MaxNoteRunes; nothing was decided.
	ErrNoteTooLong = fmt.Errorf("the note is over %d characters", MaxNoteRunes)
	// ErrNoteOnApproval: a note says why a send is rejected.
	ErrNoteOnApproval = errors.New("a note goes with a rejection, not an approval")
)

// noteWithheld stands for a note that could not be checked for held secrets.
const noteWithheld = "[note not stored: the secrets agent access covers could not be read]"

// checkNote is note as a rejection takes it, refused when too long.
func checkNote(note string) (string, error) {
	note = strings.TrimSpace(strings.ToValidUTF8(note, ""))
	if utf8.RuneCountInString(note) > MaxNoteRunes {
		return "", ErrNoteTooLong
	}
	return note, nil
}

// maskNote takes out of a note the values of the secrets agent access covers,
// as out of the rest of a card: the note is read by the agent that prepared the
// send.
func (s Store) maskNote(ctx context.Context, note string) string {
	if note == "" {
		return ""
	}
	values, readable := secrets.GrantedValues(ctx, s.DB, s.Profile)
	if !readable {
		return noteWithheld
	}
	return secrets.MaskValues(slices.Collect(maps.Values(values)), note)
}

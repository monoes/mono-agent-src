package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/ai/chat"
)

const (
	// maxPersonBody is the biggest request body the people write route reads.
	maxPersonBody = 64 << 10
	// maxPersonListLen caps emails and phones, maxPersonCustomKeys custom_fields.
	maxPersonListLen    = 50
	maxPersonCustomKeys = 100
	// maxPersonTextRunes caps each text of the body.
	maxPersonTextRunes = 4096
)

// POST /profiles/{profile}/people
// Creates or updates a person with the arguments of the person_upsert tool, as an
// agent: it never approves a person for outreach, records consent or lifts a
// do-not-contact mark (403).
func (s *Server) handlePersonUpsert(w http.ResponseWriter, r *http.Request) {
	if err := paramsOnly(r); err != nil {
		badRequest(w, err)
		return
	}
	var body map[string]any
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPersonBody))
	err := dec.Decode(&body)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = errors.New("one JSON object is expected")
		}
	}
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the body is at most %d bytes", maxPersonBody))
		return
	case err != nil || body == nil:
		writeError(w, http.StatusBadRequest, "the body is one JSON object with the fields of person_upsert")
		return
	}
	if err := checkPersonBody(body); err != nil {
		badRequest(w, err)
		return
	}
	raw, _ := json.Marshal(body)
	id, err := chat.UpsertPerson(r.Context(), s.rt.db.DB, profileOf(r), raw, "the HTTP API")
	if err != nil {
		dataFail(w, "save person", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"person_id": id})
}

// checkPersonBody refuses a key person_upsert does not take, a text with control or
// format characters or over maxPersonTextRunes, and lists or maps past their caps.
func checkPersonBody(body map[string]any) error {
	for k, v := range body {
		if !slices.Contains(chat.UpsertArgKeys, k) {
			return fmt.Errorf("%q is not a field of a person", k)
		}
		switch x := v.(type) {
		case string:
			if err := checkPersonText(k, x); err != nil {
				return err
			}
		case []any:
			if len(x) > maxPersonListLen {
				return fmt.Errorf("%s holds at most %d entries", k, maxPersonListLen)
			}
			for _, e := range x {
				if s, ok := e.(string); ok {
					if err := checkPersonText(k, s); err != nil {
						return err
					}
				}
			}
		case map[string]any:
			if len(x) > maxPersonCustomKeys {
				return fmt.Errorf("%s holds at most %d keys", k, maxPersonCustomKeys)
			}
			for ck, cv := range x {
				if err := checkPersonText(k+" key", ck); err != nil {
					return err
				}
				if s, ok := cv.(string); ok {
					if err := checkPersonText(k+"."+ck, s); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func checkPersonText(field, s string) error {
	if utf8.RuneCountInString(s) > maxPersonTextRunes || !cleanText(s) {
		return fmt.Errorf("%s is at most %d characters, without control or format characters", field, maxPersonTextRunes)
	}
	return nil
}

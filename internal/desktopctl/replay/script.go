// Package replay turns a verified run of desktop actions into a script, and
// runs it again through the helper. Targets are named by structure, never by
// position; anything unclear stops the run; the helper asks the user again for
// every send, payment or delete, whatever grant the caller holds; and no
// secret is written to the script.
package replay

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// Version of the script format.
const Version = 1

// Script is a saved run.
type Script struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Steps   []Step `json:"steps"`
	// Inputs are the values to supply at run time.
	Inputs []string `json:"inputs,omitempty"`
}

// Step is one action.
type Step struct {
	App      string            `json:"app"`
	BundleID string            `json:"bundle_id,omitempty"`
	Action   string            `json:"action"`
	Target   *desktopctl.Match `json:"target,omitempty"`
	// Text is literal; Input names a run-time value instead.
	Text      string `json:"text,omitempty"`
	Input     string `json:"input,omitempty"`
	Secret    string `json:"secret,omitempty"` // vault entry name
	Key       string `json:"key,omitempty"`
	Direction string `json:"direction,omitempty"`
	Amount    int    `json:"amount,omitempty"`
	// Level is what the step was when recorded; 2 is always asked again.
	Level      desktopctl.Level `json:"level"`
	Expect     string           `json:"expect,omitempty"`
	ExpectGone string           `json:"expect_gone,omitempty"`
}

// Options of FromRun.
type Options struct {
	// KeepText stores typed text that does not look sensitive; else every
	// typed value becomes an input.
	KeepText bool
	// Last takes only the last n actions; 0 takes all.
	Last int
}

var (
	tokenRe  = regexp.MustCompile(`[A-Za-z0-9+/_\-=.!@#$%^&*]{12,}`)
	digitsRe = regexp.MustCompile(`(\d[ \-]?){7,}`)
	secretRe = regexp.MustCompile(`(?i)(password|passwd|passcode|passphrase|secret|token|api[ _-]?key|bearer|private key|\bpin\b|\bcvv\b|\bcvc\b|\biban\b)`)
)

// sensitive reports text that may be a secret or personal. It is a guess that
// errs towards yes, which only costs an input at run time.
func sensitive(s string) bool {
	return secretRe.MatchString(s) || digitsRe.MatchString(s) || strings.Contains(s, "@") || mixedToken(s)
}

// mixedToken is a long unbroken run mixing letters and digits, as keys and
// passwords are.
func mixedToken(s string) bool {
	for _, t := range tokenRe.FindAllString(s, -1) {
		if strings.ContainsAny(t, "0123456789") && strings.ToLower(t) != strings.ToUpper(t) {
			return true
		}
	}
	return false
}

// FromRun builds a script from a caller's performed actions. A run that did
// not verify, or a step that cannot be named safely, gives no script.
func FromRun(name string, run []desktopctl.Performed, o Options) (*Script, error) {
	if o.Last > 0 && o.Last < len(run) {
		run = run[len(run)-o.Last:]
	}
	if len(run) == 0 {
		return nil, errors.New("there are no performed actions to save in this session")
	}
	s := &Script{Version: Version, Name: name}
	typedKeys := 0
	for i, p := range run {
		fail := func(why string) (*Script, error) {
			return nil, fmt.Errorf("step %d (%s in %s) cannot be saved: %s", i+1, p.Action, p.App, why)
		}
		if d := p.Delivery.State; d != "delivered_verified" && d != "delivered_unverified" {
			return fail("its delivery was not certain (" + d + ")")
		}
		if p.Verified != nil && !*p.Verified {
			return fail("its expected result did not appear")
		}
		if p.ByPoint {
			return fail("it was done at a point of a screenshot, which a replay cannot find again")
		}
		st := Step{App: p.App, BundleID: p.BundleID, Action: p.Action, Key: p.Key, Direction: p.Direction,
			Amount: p.Amount, Level: p.Level, Secret: p.Secret}
		if p.Role != "" {
			if !p.Unique {
				return fail("only its position told the element apart from another")
			}
			if mixedToken(p.Name) || mixedToken(p.Description) || mixedToken(p.Path) {
				return fail("the element's name looks like it holds a secret")
			}
			st.Target = &desktopctl.Match{Role: p.Role, Name: p.Name, Description: p.Description, Path: p.Path}
		}
		if p.Action == desktopctl.ActPress && len([]rune(p.Key)) == 1 {
			if typedKeys++; typedKeys > 2 {
				return fail("text typed key by key may be a secret: use type")
			}
		} else {
			typedKeys = 0
		}
		if p.Text != "" {
			if o.KeepText && !sensitive(p.Text) && !secretRe.MatchString(p.Name+" "+p.Description) {
				st.Text = p.Text
			} else {
				st.Input = fmt.Sprintf("text%d", len(s.Inputs)+1)
				s.Inputs = append(s.Inputs, st.Input)
			}
		}
		st.Expect = expectation(p.Expect, p.Text, st.Input)
		st.ExpectGone = expectation(p.ExpectGone, p.Text, st.Input)
		s.Steps = append(s.Steps, st)
	}
	return s, nil
}

// expectation keeps an expected text only when it can hold no secret: one that
// repeats the typed input becomes a reference to it.
func expectation(want, typed, input string) string {
	switch {
	case want == "":
		return ""
	case input != "" && strings.EqualFold(want, typed):
		return "{{" + input + "}}"
	case sensitive(want) || (input != "" && strings.Contains(strings.ToLower(typed), strings.ToLower(want))):
		return ""
	}
	return want
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,79}$`)

// Path is where the script called name lives in dir.
func Path(dir, name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", fmt.Errorf("a replay name is letters, digits, spaces, '.', '_' or '-', not %q", name)
	}
	return filepath.Join(dir, name+".json"), nil
}

// Save writes s, private to the user.
func Save(path string, s *Script) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// Load reads a script.
func Load(path string) (*Script, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Script
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("replay file: %w", err)
	}
	if s.Version != Version || len(s.Steps) == 0 {
		return nil, errors.New("replay file: unsupported version or no steps")
	}
	return &s, nil
}

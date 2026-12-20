// Package agentctx resolves the context bundle a chat starts with: the
// generated App map, the global and profile instruction layers, and the chat
// kind's addendum (and, for coder chats, the repo's own AGENTS.md or
// CLAUDE.md, read and never written). It is read-only towards the runtime
// and holds no secret values.
package agentctx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Chat kinds.
const (
	KindDefault = "default"
	KindCoder   = "coder"
	KindOrg     = "org"
)

// Size caps, in bytes. A layer past its cap is cut at a rune boundary and
// marked; the whole bundle past MaxBundleBytes drops the last layers' tails.
const (
	MaxLayerBytes  = 16 * 1024
	MaxBundleBytes = 48 * 1024
)

// InstructionsFile is the file name of a user-written instruction layer.
const InstructionsFile = "instructions.md"

// Layer is one part of the bundle.
type Layer struct {
	Name      string `json:"name"`
	Source    string `json:"source"`
	Text      string `json:"text"`
	Bytes     int    `json:"bytes"`
	Tokens    int    `json:"tokens"` // estimate: one per four bytes
	Truncated bool   `json:"truncated,omitempty"`
}

// Bundle is the resolved context, layers in the order they are given to the
// runtime (later wins on conflict).
type Bundle struct {
	Kind   string  `json:"kind"`
	Layers []Layer `json:"layers"`
}

// Prompt joins the layers into one system prompt text.
func (b Bundle) Prompt() string {
	var sb strings.Builder
	for _, l := range b.Layers {
		if l.Text == "" {
			continue
		}
		fmt.Fprintf(&sb, "## %s\n\n%s\n\n", l.Name, strings.TrimSpace(l.Text))
	}
	return strings.TrimSpace(sb.String())
}

// Options says where each layer comes from. An empty path skips that layer.
type Options struct {
	Kind string
	// GlobalDir holds the global instructions.md (~/.monoagent).
	GlobalDir string
	// ProfileDir holds the profile's instructions.md (<profile folder>/.monoagent).
	ProfileDir string
	// RepoDir is the coder chat's working folder; only its AGENTS.md and
	// CLAUDE.md are read.
	RepoDir string
	// State is the bounded per-profile snapshot text (names and counts only).
	State string
}

// ValidKind reports whether k is a chat kind.
func ValidKind(k string) bool { return k == KindDefault || k == KindCoder || k == KindOrg }

// Resolve builds the bundle. A missing file is not an error; an unreadable
// or non-regular one is skipped and named in the layer's source.
func Resolve(o Options) (Bundle, error) {
	if o.Kind == "" {
		o.Kind = KindDefault
	}
	if !ValidKind(o.Kind) {
		return Bundle{}, fmt.Errorf("unknown chat kind %q (want default, coder or org)", o.Kind)
	}
	b := Bundle{Kind: o.Kind}
	add := func(name, source, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		l := Layer{Name: name, Source: source, Text: text}
		if len(l.Text) > MaxLayerBytes {
			l.Text, l.Truncated = cut(l.Text, MaxLayerBytes), true
		}
		b.Layers = append(b.Layers, l)
	}
	add("App map", "generated", AppMap(o.Kind))
	add("Profile state", "generated", o.State)
	if o.GlobalDir != "" {
		add("Global instructions", filepath.Join(o.GlobalDir, InstructionsFile), readLayer(filepath.Join(o.GlobalDir, InstructionsFile)))
	}
	if o.ProfileDir != "" {
		add("Profile instructions", filepath.Join(o.ProfileDir, InstructionsFile), readLayer(filepath.Join(o.ProfileDir, InstructionsFile)))
	}
	add("Chat kind: "+o.Kind, "built in", kindAddendum(o.Kind))
	if o.Kind == KindCoder && o.RepoDir != "" {
		for _, n := range []string{"AGENTS.md", "CLAUDE.md"} {
			p := filepath.Join(o.RepoDir, n)
			add("Repository "+n, p, readLayer(p))
		}
	}
	total := 0
	for i := range b.Layers {
		l := &b.Layers[i]
		if room := MaxBundleBytes - total; len(l.Text) > room {
			if room < 0 {
				room = 0
			}
			l.Text, l.Truncated = cut(l.Text, room), true
		}
		l.Bytes = len(l.Text)
		l.Tokens = (l.Bytes + 3) / 4
		total += l.Bytes
	}
	return b, nil
}

func kindAddendum(kind string) string {
	switch kind {
	case KindCoder:
		return "This is a coder chat: work in the folder you were started in. Its own AGENTS.md or CLAUDE.md, shown below when present, is read only; do not rewrite it."
	case KindOrg:
		return "This chat runs an agent team: say who does what, and save what the team produces to the domain the App map names."
	}
	return "This is a regular chat."
}

// readLayer reads a regular file (never a link or device) up to the cap plus
// a margin; "" when it is absent or not usable.
func readLayer(path string) string {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxLayerBytes+utf8.UTFMax+1))
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(data), "")
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ErrTooLarge is returned by Write for text past MaxLayerBytes.
var ErrTooLarge = errors.New("instructions are too long")

// Write stores text as dir's instructions.md (0600; dir is created 0700).
// Empty text removes the file. It refuses to write through a link.
func Write(dir, text string) error {
	if len(text) > MaxLayerBytes {
		return fmt.Errorf("%w: %d bytes, the limit is %d", ErrTooLarge, len(text), MaxLayerBytes)
	}
	if !utf8.ValidString(text) {
		return errors.New("instructions must be UTF-8 text")
	}
	path := filepath.Join(dir, InstructionsFile)
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if strings.TrimSpace(text) == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".instructions-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Read returns dir's instructions text ("" when none).
func Read(dir string) string { return readLayer(filepath.Join(dir, InstructionsFile)) }

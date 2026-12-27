package hilsend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/secrets"
)

// Run is what Resolve asks a Runner to perform: the original node, with the
// exact previewed payload (edits applied). ApprovalID and Proof go into the
// performing process's environment (EnvApprovalID, EnvApprovalProof) so Guard
// lets that one send through.
type Run struct {
	NodeType   string
	Config     map[string]interface{}
	Input      []map[string]interface{}
	ApprovalID string
	Proof      string
	PreparedBy PreparedBy
}

// Runner performs a Run and returns the node's output. The CLI's runner starts
// `monoagentcli node run`, so browser sessions, credentials and the
// publication registration work as they do for any node run; tests inject a
// fake.
type Runner func(ctx context.Context, r Run) (json.RawMessage, error)

// notMade is the error of a decision that moved nothing: none without a digest
// (deciding again reports the item's state), else why the card's item could
// not be decided.
func (e Edit) notMade(p Payload) error {
	switch {
	case e.IfDigest == "":
		return nil
	case p.State == StatePending:
		return fmt.Errorf("send item %s: %w", p.ID, ErrChanged)
	}
	return fmt.Errorf("send item %s: %w (it is %s)", p.ID, ErrDecided, p.State)
}

// Edit overrides the text and/or subject before approving (nil keeps it).
// IfDigest, when set, is the Digest of the item as the person saw it: the
// decision (and the edit, in the same write) is made only while the item is
// pending and still has it, else ErrDecided or ErrChanged.
type Edit struct {
	Text, Subject *string
	IfDigest      string
	// Note is why the item is rejected, stored on it (rejection only; at
	// most MaxNoteRunes).
	Note string
}

// Resolve approves or rejects a send item.
//
// Approving performs the send exactly once: the item moves from pending to
// approved with a single atomic update, so a second Resolve (a double click,
// a retry) finds it no longer pending and returns its current state without
// running anything. A failed send is final too: the item stays failed with its
// error, and sending again means preparing a new item.
// Rejecting never runs anything. always (approve only) also remembers the
// destination so later sends to it from an agent go out without a card.
func Resolve(ctx context.Context, st Store, id string, approve bool, edit Edit, always bool, run Runner) (Payload, error) {
	if approve && edit.Note != "" {
		return Payload{}, ErrNoteOnApproval
	}
	if !approve {
		note, err := checkNote(edit.Note)
		if err != nil {
			return Payload{}, err
		}
		p, done, err := st.reject(ctx, id, edit.IfDigest, note)
		if err == nil && !done {
			err = edit.notMade(p)
		}
		return p, err
	}
	// Before the edit and the claim: the item stays pending, as it was. A
	// card that can't show what the step sends isn't approved, nor edited
	// on the way; always-allow needs a recipient a rule can stand for.
	// claim checks again on what it claims.
	if p, err := st.Get(ctx, id); err != nil {
		return p, err
	} else if p.State == StatePending && p.Unreviewable != "" {
		return p, fmt.Errorf("send item %s: %w (%s)", p.ID, ErrUnreviewable, p.Unreviewable)
	} else if always && p.Recipient.Label {
		return p, ErrAlwaysLabel
	}
	// The references are checked with the edit applied in memory, before it is
	// saved: a refused approval does not keep a bad edit. Nothing is read or
	// audited by the check; a refusal leaves the card pending.
	// Verify local attachment contents match the SHA-256 recorded when the card
	// was created and copy each file into a private per-approval snapshot dir so
	// a later rewrite of the source file cannot change what the send transmits.
	var attSnap map[string]string
	cleanupSnap := func() {}
	if r, ferr := st.find(ctx, id); ferr == nil {
		if p0, rp0, perr := r.payload(); perr == nil && p0.State == StatePending {
			if edit.Text != nil {
				p0.Text = *edit.Text
			}
			if edit.Subject != nil {
				p0.Subject = *edit.Subject
			}
			if _, _, _, err := st.resolveHeldReplay(ctx, p0, rp0, replayConfig(p0, rp0), true); err != nil {
				return p0, err
			}
			var serr error
			attSnap, cleanupSnap, serr = snapshotAttachments(p0)
			if serr != nil {
				return p0, serr
			}
		}
	}
	defer cleanupSnap()
	if edit.IfDigest == "" && (edit.Text != nil || edit.Subject != nil) {
		// A non-pending item can't be edited; claim below reports its state.
		// A card with no text (or no subject) to edit is not approved with
		// the edit dropped: nothing is sent, and the item stays pending.
		if p, err := st.Edit(ctx, id, edit.Text, edit.Subject); errors.Is(err, ErrNotFound) {
			return Payload{}, err
		} else if errors.Is(err, ErrNoText) || errors.Is(err, ErrNoSubject) {
			return p, err
		}
	}
	var atClaim Edit // with a digest, the claim itself checks it and writes the edit
	if edit.IfDigest != "" {
		atClaim = edit
	}
	p, rp, proof, claimed, err := st.claimWith(ctx, id, always, atClaim)
	if err == nil && !claimed {
		err = edit.notMade(p)
	}
	if err != nil || !claimed {
		return p, err
	}
	if always {
		// Keyed on the recipient as the send addressed it; an item queued
		// before Address existed falls back to the card's identity.
		addr := rp.Address
		if addr == "" {
			addr = keyOf(p.Recipient)
		}
		if err := st.Allow(ctx, Allow{Action: p.Action, Platform: p.Account.Platform, Account: ruleAccount(p.Account.Handle, rp.Connection), Recipient: addr}); err != nil {
			return st.finishErr(ctx, p.ID, err)
		}
	}
	cfg, input, read, herr := st.resolveHeldReplay(ctx, p, rp, replayConfig(p, rp), false)
	if herr != nil {
		// The grant went between the check and the claim: nothing is sent.
		return st.finishErr(ctx, p.ID, herr)
	}
	if len(attSnap) > 0 {
		rewriteAttachmentPaths(cfg, attSnap)
	}
	stopBeat := st.beat(ctx, p.ID)
	result, runErr := run(ctx, Run{NodeType: rp.NodeType, Config: cfg, Input: input, ApprovalID: p.ID, Proof: proof, PreparedBy: p.PreparedBy})
	stopBeat()
	if len(read) > 0 {
		// What the send echoes back (its result, its error) is stored on the
		// card: the values it just carried stay out of it.
		result = maskJSON(read, result)
		if runErr != nil {
			runErr = errors.New(secrets.MaskValues(read, runErr.Error()))
		}
	}
	// The send already ran: its outcome is written even if ctx ended meanwhile,
	// or the card stays "approved" with no way to learn what happened.
	out, err := st.finish(context.WithoutCancel(ctx), p.ID, result, runErr)
	if err != nil {
		return out, err
	}
	out.AlwaysAllowed = always
	return out, nil
}

// replayConfig is the config the approved run gets: the stored one with the
// card's text and subject (edits included) put in.
func replayConfig(p Payload, rp replay) map[string]interface{} {
	cfg := cloneMap(rp.Config)
	if rp.TextField != "" {
		setAt(cfg, rp.TextField, p.Text)
	}
	if rp.SubjectKey != "" {
		setAt(cfg, rp.SubjectKey, p.Subject)
	}
	return cfg
}

func (s Store) finishErr(ctx context.Context, id string, cause error) (Payload, error) {
	p, err := s.finish(ctx, id, nil, cause)
	if err != nil {
		return p, err
	}
	return p, nil
}

// File is an attachment resolved to a readable local file.
type File struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Mime string `json:"mime,omitempty"`
	Size int64  `json:"size"`
	Kind string `json:"kind"`
}

// MaxPreviewBytes bounds what the preview command serves.
const MaxPreviewBytes = 50 << 20

// ErrOutsideRoots: the file is not under a folder the preview may read.
var ErrOutsideRoots = errors.New("attachment is outside the folders a preview may read")

// AttachmentFile resolves attachment n of p to a local file that lies under
// one of roots (the profile folder, the downloads folder, the chat folder).
// Relative paths are taken from the first root. Symbolic links are followed
// before the check, so a link cannot lead out; a path with .. cannot either.
func AttachmentFile(p Payload, n int, roots []string) (File, error) {
	if n < 0 || n >= len(p.Attachments) {
		return File{}, fmt.Errorf("attachment %d: this item has %d", n, len(p.Attachments))
	}
	a := p.Attachments[n]
	if a.Path == "" {
		return File{}, fmt.Errorf("attachment %d is a link (%s), not a file", n, a.URL)
	}
	var real []string
	for _, r := range roots {
		if r == "" {
			continue
		}
		if abs, err := filepath.EvalSymlinks(r); err == nil {
			real = append(real, abs)
		}
	}
	if len(real) == 0 {
		return File{}, ErrOutsideRoots
	}
	path := a.Path
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(real[0], path)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return File{}, fmt.Errorf("attachment %d: %w", n, err)
	}
	inside := false
	for _, r := range real {
		if rel, err := filepath.Rel(r, resolved); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			inside = true
		}
	}
	if !inside {
		return File{}, ErrOutsideRoots
	}
	st, err := os.Stat(resolved)
	if err != nil {
		return File{}, err
	}
	if !st.Mode().IsRegular() {
		return File{}, fmt.Errorf("attachment %d is not a regular file", n)
	}
	if st.Size() > MaxPreviewBytes {
		return File{}, fmt.Errorf("attachment %d is %d bytes, over the %d byte preview limit", n, st.Size(), MaxPreviewBytes)
	}
	if a.SHA256 != "" {
		if _, got, ok := hashLocalFile(resolved); !ok || got != a.SHA256 {
			return File{}, fmt.Errorf("attachment %d (%s): %w", n, a.Name, ErrChanged)
		}
	}
	return File{Path: resolved, Name: a.Name, Mime: a.Mime, Size: st.Size(), Kind: a.Kind}, nil
}

// snapshotAttachments verifies every local file attachment on p against its
// recorded SHA-256 and copies each verified file into a private 0700 directory
// (preserving its base filename). It returns a map from original attachment
// path to snapshot path and a cleanup function that removes the directory.
// Any missing, unreadable, newly-appearing, or modified file fails with
// ErrChanged so the item stays pending and nothing is sent.
func snapshotAttachments(p Payload) (map[string]string, func(), error) {
	noop := func() {}
	if len(p.Attachments) == 0 {
		return nil, noop, nil
	}
	var snapDir string
	cleanup := func() {
		if snapDir != "" {
			_ = os.RemoveAll(snapDir)
		}
	}
	replacements := make(map[string]string)
	for i, a := range p.Attachments {
		if a.Path == "" {
			continue // link
		}
		if a.SHA256 == "" {
			// File was absent or not regular at queue time; if a regular file
			// appeared at that path since, refuse so unreviewed bytes are never sent.
			if st, err := os.Stat(a.Path); err == nil && st.Mode().IsRegular() {
				cleanup()
				return nil, noop, fmt.Errorf("send item %s: attachment %q appeared after card was created: %w", p.ID, a.Name, ErrChanged)
			}
			continue
		}
		if _, done := replacements[a.Path]; done {
			continue
		}
		if snapDir == "" {
			dir, err := os.MkdirTemp("", "monoagent-hilsend-*")
			if err != nil {
				return nil, noop, fmt.Errorf("send item %s: snapshot attachments: %w", p.ID, err)
			}
			_ = os.Chmod(dir, 0700)
			snapDir = dir
		}
		sub := filepath.Join(snapDir, strconv.Itoa(i))
		if err := os.MkdirAll(sub, 0700); err != nil {
			cleanup()
			return nil, noop, fmt.Errorf("send item %s: snapshot attachments: %w", p.ID, err)
		}
		base := filepath.Base(a.Path)
		if base == "" || base == "." || base == string(filepath.Separator) {
			base = fmt.Sprintf("attachment-%d", i)
		}
		snapPath := filepath.Join(sub, base)
		if err := copyAndVerifySHA256(a.Path, snapPath, a.SHA256); err != nil {
			cleanup()
			return nil, noop, fmt.Errorf("send item %s: attachment %q: %w", p.ID, a.Name, err)
		}
		replacements[a.Path] = snapPath
	}
	return replacements, cleanup, nil
}

func copyAndVerifySHA256(srcPath, dstPath, wantSHA256 string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("no longer readable: %w", ErrChanged)
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %w", ErrChanged)
	}
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(dst, h), src)
	closeErr := dst.Close()
	if copyErr != nil {
		return fmt.Errorf("read failed: %w", ErrChanged)
	}
	if closeErr != nil {
		return closeErr
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA256 {
		return fmt.Errorf("contents changed since card was created: %w", ErrChanged)
	}
	return nil
}

// rewriteAttachmentPaths updates every attachment key in cfg whose value
// matches an original path in replacements to point at the verified snapshot.
func rewriteAttachmentPaths(cfg map[string]interface{}, replacements map[string]string) {
	if cfg == nil || len(replacements) == 0 {
		return
	}
	for _, k := range attachmentKeys {
		v, ok := cfg[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			trimmed := strings.TrimSpace(x)
			if rep, ok := replacements[trimmed]; ok {
				cfg[k] = rep
				continue
			}
			// Handle comma/semicolon-separated attachment strings.
			if strings.ContainsAny(x, ",;") {
				sep := ","
				if !strings.Contains(x, ",") && strings.Contains(x, ";") {
					sep = ";"
				}
				parts := strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ';' })
				changed := false
				for i, p := range parts {
					pt := strings.TrimSpace(p)
					if rep, ok := replacements[pt]; ok {
						parts[i] = rep
						changed = true
					} else {
						parts[i] = pt
					}
				}
				if changed {
					cfg[k] = strings.Join(parts, sep)
				}
			}
		case []string:
			out := make([]string, len(x))
			for i, p := range x {
				pt := strings.TrimSpace(p)
				if rep, ok := replacements[pt]; ok {
					out[i] = rep
				} else {
					out[i] = p
				}
			}
			cfg[k] = out
		case []interface{}:
			out := make([]interface{}, len(x))
			for i, e := range x {
				if s, ok := e.(string); ok {
					st := strings.TrimSpace(s)
					if rep, ok := replacements[st]; ok {
						out[i] = rep
						continue
					}
				}
				out[i] = e
			}
			cfg[k] = out
		}
	}
}

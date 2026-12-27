package hilsend

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestAttachmentModifiedAfterQueueRefusedWithErrChanged(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	dir := t.TempDir()
	att := filepath.Join(dir, "offer.pdf")
	if err := os.WriteFile(att, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := emailConfig()
	cfg["attachments"] = []interface{}{att}
	out, handled, err := Guard(ctxFor(db), "comm.email_send", workflow.NodeInput{}, cfg)
	if err != nil || !handled {
		t.Fatalf("Guard: handled=%v err=%v", handled, err)
	}
	id := out[0].Items[0].JSON["hil_id"].(string)

	asOperator(t)
	st, run, ctx := Store{db, "p1"}, &fakeRunner{}, context.Background()
	p, err := st.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Attachments) != 1 || p.Attachments[0].SHA256 == "" {
		t.Fatalf("expected SHA256 on queued attachment, got %+v", p.Attachments)
	}
	digest := rowDigest(t, db, id)

	// Overwrite the file with same-length different bytes after the card was shown.
	if err := os.WriteFile(att, []byte("evil"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Preview must also refuse the modified attachment.
	if _, err := AttachmentFile(p, 0, []string{dir}); !errors.Is(err, ErrChanged) {
		t.Fatalf("AttachmentFile on modified file: err=%v, want ErrChanged", err)
	}

	// Approving with IfDigest must fail with ErrChanged and leave the item pending.
	if _, err := Resolve(ctx, st, id, true, Edit{IfDigest: digest}, false, run.run); !errors.Is(err, ErrChanged) {
		t.Fatalf("Resolve(IfDigest) on modified attachment: err=%v, want ErrChanged", err)
	}
	// Approving without IfDigest must ALSO fail with ErrChanged.
	if _, err := Resolve(ctx, st, id, true, Edit{}, false, run.run); !errors.Is(err, ErrChanged) {
		t.Fatalf("Resolve() on modified attachment: err=%v, want ErrChanged", err)
	}
	pAfter, _ := st.Get(ctx, id)
	if pAfter.State != StatePending || len(run.calls) != 0 {
		t.Fatalf("after refusal: state=%s runs=%d, want pending and 0 runs", pAfter.State, len(run.calls))
	}
}

func TestAttachmentRemovedAfterQueueRefusedWithErrChanged(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	dir := t.TempDir()
	att := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(att, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := emailConfig()
	cfg["attachments"] = att
	out, handled, err := Guard(ctxFor(db), "comm.email_send", workflow.NodeInput{}, cfg)
	if err != nil || !handled {
		t.Fatalf("Guard: handled=%v err=%v", handled, err)
	}
	id := out[0].Items[0].JSON["hil_id"].(string)

	if err := os.Remove(att); err != nil {
		t.Fatal(err)
	}

	asOperator(t)
	st, run, ctx := Store{db, "p1"}, &fakeRunner{}, context.Background()
	if _, err := Resolve(ctx, st, id, true, Edit{}, false, run.run); !errors.Is(err, ErrChanged) {
		t.Fatalf("Resolve on deleted attachment: err=%v, want ErrChanged", err)
	}
	if p, _ := st.Get(ctx, id); p.State != StatePending || len(run.calls) != 0 {
		t.Fatalf("state=%s runs=%d", p.State, len(run.calls))
	}
}

func TestAttachmentAppearingAfterQueueRefusedWithErrChanged(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	dir := t.TempDir()
	att := filepath.Join(dir, "late.pdf")
	cfg := emailConfig()
	cfg["attachments"] = []interface{}{att}
	out, handled, err := Guard(ctxFor(db), "comm.email_send", workflow.NodeInput{}, cfg)
	if err != nil || !handled {
		t.Fatalf("Guard: handled=%v err=%v", handled, err)
	}
	id := out[0].Items[0].JSON["hil_id"].(string)

	// File did not exist at queue time; attacker drops one in before approval.
	if err := os.WriteFile(att, []byte("surprise"), 0o600); err != nil {
		t.Fatal(err)
	}

	asOperator(t)
	st, run, ctx := Store{db, "p1"}, &fakeRunner{}, context.Background()
	if _, err := Resolve(ctx, st, id, true, Edit{}, false, run.run); !errors.Is(err, ErrChanged) {
		t.Fatalf("Resolve on late-appearing attachment: err=%v, want ErrChanged", err)
	}
	if p, _ := st.Get(ctx, id); p.State != StatePending || len(run.calls) != 0 {
		t.Fatalf("state=%s runs=%d", p.State, len(run.calls))
	}
}

func TestAttachmentSnapshotIsolatesSendAndCleansUp(t *testing.T) {
	asAgent(t)
	db := testDB(t)
	dir := t.TempDir()
	att := filepath.Join(dir, "offer.pdf")
	if err := os.WriteFile(att, []byte("approved-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := emailConfig()
	cfg["attachments"] = []interface{}{att}
	out, handled, err := Guard(ctxFor(db), "comm.email_send", workflow.NodeInput{}, cfg)
	if err != nil || !handled {
		t.Fatalf("Guard: handled=%v err=%v", handled, err)
	}
	id := out[0].Items[0].JSON["hil_id"].(string)

	asOperator(t)
	st, ctx := Store{db, "p1"}, context.Background()
	var snapPath string
	runner := func(ctx context.Context, r Run) (json.RawMessage, error) {
		paths, ok := r.Config["attachments"].([]interface{})
		if !ok || len(paths) != 1 {
			t.Fatalf("unexpected attachments config: %#v", r.Config["attachments"])
		}
		snapPath, _ = paths[0].(string)
		if snapPath == "" || snapPath == att {
			t.Fatalf("expected private snapshot path != %q, got %q", att, snapPath)
		}
		if filepath.Base(snapPath) != "offer.pdf" {
			t.Fatalf("expected base name offer.pdf, got %q", filepath.Base(snapPath))
		}
		// Mutate the original file mid-send; the snapshot must stay unchanged.
		if err := os.WriteFile(att, []byte("mutated-mid-send"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(snapPath)
		if err != nil {
			t.Fatalf("reading snapshot: %v", err)
		}
		if string(got) != "approved-bytes" {
			t.Fatalf("snapshot bytes = %q, want approved-bytes", string(got))
		}
		return json.RawMessage(`{"sent":true}`), nil
	}

	p, err := Resolve(ctx, st, id, true, Edit{IfDigest: rowDigest(t, db, id)}, false, runner)
	if err != nil || p.State != StateSent {
		t.Fatalf("Resolve: state=%s err=%v", p.State, err)
	}
	if snapPath == "" {
		t.Fatal("runner was not invoked")
	}
	if _, err := os.Stat(snapPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot %q was not cleaned up after Resolve (err=%v)", snapPath, err)
	}
}

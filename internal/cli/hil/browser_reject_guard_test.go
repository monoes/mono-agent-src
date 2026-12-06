package hil

import (
	"testing"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/extension"
)

// A chat card's rejection of a browser submit, site or pairing item lands only
// while the item is what the card showed: one UPDATE checks the row and
// decides. A change between the digest check and that write leaves the item
// pending (and a pairing claim undecided); with no change the rejection lands.
func TestACardsRejectionOfABrowserItemIsOneGuardedDecision(t *testing.T) {
	cfg, db, _ := hilSuggestEnv(t, false, nil)
	claim, _, err := extension.CreatePendingClaim(extension.PendingClaim{Label: "Edge", Origin: "chrome-extension://aaaa"})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{
		"submit": `{"kind":"` + browserctl.SubmitKind + `"}`,
		"site":   `{"kind":"` + browserctl.SiteKind + `","origin":"https://example.test"}`,
		"pair":   `{"kind":"` + extension.PairCardKind + `","claim":"` + claim.ID + `"}`,
	}
	for id, nc := range kinds {
		if _, err := db.Exec(`INSERT INTO hil_pending (id, execution_id, workflow_id, node_id, node_name, status, readonly_data, editable_data, node_config, profile_id)
			VALUES (?, ?, '', 'n', 'Review', 'pending', '{}', '{}', ?, 'default')`, id, "x-"+id, nc); err != nil {
			t.Fatal(err)
		}
	}
	items, err := runHIL(t, cfg, "list")
	if err != nil || len(items) != 3 {
		t.Fatalf("%v %+v", err, items)
	}
	reject := func(id, digest string) error {
		deps := testDeps(cfg)
		deps.RequireOperator = func(string) error { return nil }
		var err error
		captureStdout(t, func() {
			cmd := NewCommand(deps)
			cmd.SetArgs([]string{"reject", id, "--if-digest", digest})
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			err = cmd.Execute()
		})
		return err
	}
	status := func(id string) (s string) {
		_ = db.QueryRow(`SELECT status FROM hil_pending WHERE id = ?`, id).Scan(&s)
		return s
	}
	pairPending := func() bool {
		left, _ := extension.ListPendingClaims()
		return len(left) == 1
	}
	t.Cleanup(func() { betweenCheckAndDecide = nil })
	for _, it := range items {
		betweenCheckAndDecide = func() {
			if _, err := db.Exec(`UPDATE hil_pending SET editable_data = '{"note":"changed"}' WHERE id = ?`, it.ID); err != nil {
				t.Fatal(err)
			}
		}
		err := reject(it.ID, it.Digest)
		if exitCodeFor(err) != 3 || status(it.ID) != "pending" {
			t.Errorf("%s changed after the check: %v (exit %d), status %s", it.ID, err, exitCodeFor(err), status(it.ID))
		}
		if it.ID == "pair" && !pairPending() {
			t.Error("the pairing claim was denied for a card that had changed")
		}
		// As it is now, the card's rejection lands.
		betweenCheckAndDecide = nil
		now, err := runHIL(t, cfg, "list")
		if err != nil {
			t.Fatal(err)
		}
		digest := ""
		for _, n := range now {
			if n.ID == it.ID {
				digest = n.Digest
			}
		}
		if err := reject(it.ID, digest); err != nil || status(it.ID) != "rejected" {
			t.Errorf("%s as shown: %v, status %s", it.ID, err, status(it.ID))
		}
	}
	if pairPending() {
		t.Error("the pairing claim was not denied")
	}
}

package websites_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/monoes/mono-agent/internal/browserctl"
	"github.com/monoes/mono-agent/internal/desktopctl/websites"
)

// The gate reads what browserctl writes, without linking it into the helper.
func TestGateFollowsTheStoredBrowserPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monoagent.db")
	full := websites.Gate(path)
	if full("https://a.example") {
		t.Fatal("no database must close")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE configs (name TEXT PRIMARY KEY, config_data TEXT, created_at TEXT, updated_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	if full("https://a.example") {
		t.Fatal("default levels must close")
	}
	if _, err := browserctl.ApplyPreset(db, browserctl.PresetAsk); err != nil {
		t.Fatal(err)
	}
	if !full("https://a.example/x") {
		t.Fatal("every kind full must open")
	}
	if _, err := browserctl.UpdatePermissions(db, func(p *browserctl.Permissions) error {
		for _, o := range []string{"bank.example", "www.shop.example", "*.corp.example", "https://mail.example:8443"} {
			if _, _, err := p.SetSite(o, browserctl.RuleBlock); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"https://bank.example", "https://login.bank.example", "https://www.shop.example", "https://shop.example",
		"https://corp.example", "https://x.corp.example", "http://mail.example"} {
		if full(u) {
			t.Errorf("%s is blocked", u)
		}
	}
	if !full("https://notbank.example") {
		t.Error("an unrelated host was blocked")
	}
	if _, err := browserctl.UpdatePermissions(db, func(p *browserctl.Permissions) error {
		return p.SetLevel(browserctl.KindOrg, browserctl.LevelAsk)
	}); err != nil {
		t.Fatal(err)
	}
	if full("https://a.example") {
		t.Fatal("one kind below full must close")
	}
}

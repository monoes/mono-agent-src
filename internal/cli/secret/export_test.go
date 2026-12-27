package secret

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/secrets"
	"github.com/monoes/mono-agent/internal/storage"
)

func TestSecretExportImport_RoundTrip(t *testing.T) {
	dbPath := newSecretCLITestDB(t)
	if _, err := runSecretCmd(t, dbPath, "add", "--kind", "secret", "--name", "openai-key", "--value", "v-test1"); err != nil {
		t.Fatalf("secret add: %v", err)
	}

	exportPath := filepath.Join(t.TempDir(), "export.json.enc")
	exportOut, err := runSecretCmd(t, dbPath, "export", "--output", exportPath)
	if err != nil {
		t.Fatalf("secret export: %v (%s)", err, exportOut)
	}
	var exportResult struct {
		Path       string `json:"path"`
		Passphrase string `json:"passphrase"`
		Exported   int    `json:"exported"`
		Skipped    int    `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(exportOut), &exportResult); err != nil {
		t.Fatalf("unmarshal export output: %v", err)
	}
	if exportResult.Passphrase == "" {
		t.Fatal("expected a non-empty generated passphrase")
	}
	if exportResult.Exported != 1 || exportResult.Skipped != 0 {
		t.Fatalf("expected 1 exported, 0 skipped, got %+v", exportResult)
	}
	if _, err := os.Stat(exportPath); err != nil {
		t.Fatalf("expected export file to exist: %v", err)
	}
	exportBytes, _ := os.ReadFile(exportPath)
	if strings.Contains(string(exportBytes), "v-test1") {
		t.Fatal("export file must not contain plaintext")
	}

	// Import into a fresh, empty vault.
	importDBPath := newSecretCLITestDB(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	orig := os.Stdin
	os.Stdin = r
	go func() {
		w.WriteString(exportResult.Passphrase + "\n")
		w.Close()
	}()
	importOut, err := runSecretCmd(t, importDBPath, "import", exportPath)
	os.Stdin = orig
	if err != nil {
		t.Fatalf("secret import: %v (%s)", err, importOut)
	}
	var importResult struct {
		Imported int `json:"imported"`
		Skipped  int `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(importOut), &importResult); err != nil {
		t.Fatalf("unmarshal import output: %v", err)
	}
	if importResult.Imported != 1 || importResult.Skipped != 0 {
		t.Fatalf("expected 1 imported, 0 skipped, got %+v", importResult)
	}

	revealOut, err := runSecretCmd(t, importDBPath, "reveal", "openai-key", "--reveal")
	if err != nil {
		t.Fatalf("secret reveal after import: %v", err)
	}
	if !strings.Contains(revealOut, "v-test1") {
		t.Fatalf("expected imported entry to decrypt correctly, got: %s", revealOut)
	}
}

func TestSecretImport_WrongPassphraseFails(t *testing.T) {
	dbPath := newSecretCLITestDB(t)
	if _, err := runSecretCmd(t, dbPath, "add", "--kind", "secret", "--name", "x", "--value", "v-one1"); err != nil {
		t.Fatalf("secret add: %v", err)
	}
	exportPath := filepath.Join(t.TempDir(), "export.json.enc")
	if _, err := runSecretCmd(t, dbPath, "export", "--output", exportPath); err != nil {
		t.Fatalf("secret export: %v", err)
	}

	importDBPath := newSecretCLITestDB(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	orig := os.Stdin
	os.Stdin = r
	go func() {
		w.WriteString("pw-incorrect1\n")
		w.Close()
	}()
	_, err = runSecretCmd(t, importDBPath, "import", exportPath)
	os.Stdin = orig
	if err == nil {
		t.Fatal("expected import with an incorrect passphrase to fail")
	}
}

func TestSecretImport_SkipsDuplicateNames(t *testing.T) {
	dbPath := newSecretCLITestDB(t)
	if _, err := runSecretCmd(t, dbPath, "add", "--kind", "secret", "--name", "shared-key", "--value", "v-one1"); err != nil {
		t.Fatalf("secret add: %v", err)
	}
	exportPath := filepath.Join(t.TempDir(), "export.json.enc")
	exportOut, err := runSecretCmd(t, dbPath, "export", "--output", exportPath)
	if err != nil {
		t.Fatalf("secret export: %v", err)
	}
	var exportResult struct {
		Passphrase string `json:"passphrase"`
	}
	if err := json.Unmarshal([]byte(exportOut), &exportResult); err != nil {
		t.Fatalf("unmarshal export output: %v", err)
	}

	// Import into the SAME vault, which already has "shared-key" — it must be skipped.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	orig := os.Stdin
	os.Stdin = r
	go func() {
		w.WriteString(exportResult.Passphrase + "\n")
		w.Close()
	}()
	importOut, err := runSecretCmd(t, dbPath, "import", exportPath)
	os.Stdin = orig
	if err != nil {
		t.Fatalf("secret import: %v (%s)", err, importOut)
	}
	var importResult struct {
		Imported int `json:"imported"`
		Skipped  int `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(importOut), &importResult); err != nil {
		t.Fatalf("unmarshal import output: %v", err)
	}
	if importResult.Imported != 0 || importResult.Skipped != 1 {
		t.Fatalf("expected 0 imported, 1 skipped, got %+v", importResult)
	}
}

func TestSecretExport_DefaultsOutputFilename(t *testing.T) {
	dbPath := newSecretCLITestDB(t)
	if _, err := runSecretCmd(t, dbPath, "add", "--kind", "secret", "--name", "x", "--value", "v-one1"); err != nil {
		t.Fatalf("secret add: %v", err)
	}

	tmpDir := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	defer os.Chdir(origWD)

	out, err := runSecretCmd(t, dbPath, "export")
	if err != nil {
		t.Fatalf("secret export: %v (%s)", err, out)
	}
	var result struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !strings.HasPrefix(result.Path, "vault-export-") || !strings.HasSuffix(result.Path, ".json.enc") {
		t.Fatalf("expected default filename pattern vault-export-*.json.enc, got %q", result.Path)
	}
	if _, err := os.Stat(result.Path); err != nil {
		t.Fatalf("expected default-named export file to exist: %v", err)
	}
}

func TestSecretExportImport_SameLabelConnectionsAndNonSecretData(t *testing.T) {
	ctx := context.Background()
	srcPath := newSecretCLITestDB(t)
	srcDB, err := storage.NewDatabase(srcPath)
	if err != nil {
		t.Fatalf("open src db: %v", err)
	}
	defer srcDB.Close()

	srcStore := connections.NewStore(srcDB.DB)
	// Two MySQL connections with the exact same generic label ("mysql").
	if err := srcStore.Save(ctx, &connections.Connection{
		ProfileID: "default", Platform: "mysql", Method: connections.MethodConnStr, Label: "mysql",
		Data: map[string]interface{}{"connection_string": "user1:pass1@tcp(host1:3306)/db1"},
	}); err != nil {
		t.Fatalf("save mysql 1: %v", err)
	}
	if err := srcStore.Save(ctx, &connections.Connection{
		ProfileID: "default", Platform: "mysql", Method: connections.MethodConnStr, Label: "mysql",
		Data: map[string]interface{}{"connection_string": "user2:pass2@tcp(host2:3306)/db2"},
	}); err != nil {
		t.Fatalf("save mysql 2: %v", err)
	}
	// SMTP connection with non-secret host/port/email + secret password.
	if err := srcStore.Save(ctx, &connections.Connection{
		ProfileID: "default", Platform: "smtp", Method: connections.MethodAppPass, Label: "smtp",
		Data: map[string]interface{}{
			"email":     "bot@example.com",
			"smtp_host": "smtp.example.com",
			"smtp_port": "587",
			"password":  "smtp-secret-pw",
		},
	}); err != nil {
		t.Fatalf("save smtp: %v", err)
	}
	// OAuth connection with expires_at + OAuth client credentials.
	if err := srcStore.Save(ctx, &connections.Connection{
		ProfileID: "default", Platform: "github", Method: connections.MethodOAuth, Label: "work", AccountID: "acct-gh",
		Data: map[string]interface{}{
			"access_token":  "gh-access-1",
			"refresh_token": "gh-refresh-1",
			"expires_at":    "2030-06-01T00:00:00Z",
			"scope":         "repo",
		},
	}); err != nil {
		t.Fatalf("save github oauth: %v", err)
	}
	if err := srcStore.SaveOAuthClient(ctx, "github", "default", "cid-123", "csec-456"); err != nil {
		t.Fatalf("SaveOAuthClient: %v", err)
	}

	passphrase := "test-passphrase-123"
	exportBytes, exported, exportSkipped, err := secrets.Export(ctx, srcDB.DB, "default", passphrase)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if exported != 4 || exportSkipped != 0 {
		t.Fatalf("expected exported=4 skipped=0, got exported=%d skipped=%d", exported, exportSkipped)
	}

	dstPath := newSecretCLITestDB(t)
	dstDB, err := storage.NewDatabase(dstPath)
	if err != nil {
		t.Fatalf("open dst db: %v", err)
	}
	defer dstDB.Close()

	imported, skipped, err := secrets.Import(ctx, dstDB.DB, "default", passphrase, exportBytes,
		rematerializeConnection, rematerializeSession)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if imported != 4 || skipped != 0 {
		t.Fatalf("expected imported=4 skipped=0, got imported=%d skipped=%d", imported, skipped)
	}

	dstStore := connections.NewStore(dstDB.DB)
	mysqlConns, err := dstStore.ListByPlatform(ctx, "mysql", "default")
	if err != nil {
		t.Fatalf("ListByPlatform mysql: %v", err)
	}
	if len(mysqlConns) != 2 {
		t.Fatalf("expected 2 distinct mysql connections, got %d", len(mysqlConns))
	}
	dsns := map[string]bool{
		mysqlConns[0].Data["connection_string"].(string): true,
		mysqlConns[1].Data["connection_string"].(string): true,
	}
	if !dsns["user1:pass1@tcp(host1:3306)/db1"] || !dsns["user2:pass2@tcp(host2:3306)/db2"] {
		t.Fatalf("mysql credentials were overwritten or lost: %+v", dsns)
	}

	smtpConns, err := dstStore.ListByPlatform(ctx, "smtp", "default")
	if err != nil || len(smtpConns) != 1 {
		t.Fatalf("ListByPlatform smtp: %v (len=%d)", err, len(smtpConns))
	}
	if smtpConns[0].Data["smtp_host"] != "smtp.example.com" || smtpConns[0].Data["smtp_port"] != "587" ||
		smtpConns[0].Data["email"] != "bot@example.com" || smtpConns[0].Data["password"] != "smtp-secret-pw" {
		t.Fatalf("smtp non-secret or secret fields lost: %+v", smtpConns[0].Data)
	}

	ghConns, err := dstStore.ListByPlatform(ctx, "github", "default")
	if err != nil || len(ghConns) != 1 {
		t.Fatalf("ListByPlatform github: %v (len=%d)", err, len(ghConns))
	}
	if ghConns[0].Data["expires_at"] != "2030-06-01T00:00:00Z" || ghConns[0].Data["scope"] != "repo" ||
		ghConns[0].Data["access_token"] != "gh-access-1" || ghConns[0].Data["refresh_token"] != "gh-refresh-1" {
		t.Fatalf("github oauth fields lost: %+v", ghConns[0].Data)
	}
	cid, csec := dstStore.GetOAuthClient(ctx, "github", "default")
	if cid != "cid-123" || csec != "csec-456" {
		t.Fatalf("expected oauth client credentials restored, got id=%q secret=%q", cid, csec)
	}
}

func TestSecretImport_ExistingConnectionPreservesNonSecretWithoutOverwritingImportedSecrets(t *testing.T) {
	ctx := context.Background()
	srcPath := newSecretCLITestDB(t)
	srcDB, err := storage.NewDatabase(srcPath)
	if err != nil {
		t.Fatalf("open src db: %v", err)
	}
	defer srcDB.Close()

	if err := connections.NewStore(srcDB.DB).Save(ctx, &connections.Connection{
		ProfileID: "default", Platform: "github", Method: connections.MethodOAuth, Label: "work",
		Data: map[string]interface{}{"access_token": "NEW-TOKEN"},
	}); err != nil {
		t.Fatalf("save src: %v", err)
	}
	data, _, _, err := secrets.Export(ctx, srcDB.DB, "default", "pw-1")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}

	dstPath := newSecretCLITestDB(t)
	dstDB, err := storage.NewDatabase(dstPath)
	if err != nil {
		t.Fatalf("open dst db: %v", err)
	}
	defer dstDB.Close()

	// Pre-existing row with old secret + non-secret expires_at.
	if _, err := dstDB.DB.Exec(`INSERT INTO connections (id, platform, method, label, account_id, data, status, last_tested, profile_id, vault_ref, created_at, updated_at)
		VALUES ('conn-old', 'github', 'oauth', 'work', '', '{"access_token":"OLD-TOKEN","expires_at":"2030-01-01T00:00:00Z"}', 'active', '', 'default', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed dst: %v", err)
	}

	imported, skipped, err := secrets.Import(ctx, dstDB.DB, "default", "pw-1", data,
		rematerializeConnection, rematerializeSession)
	if err != nil || imported != 1 || skipped != 0 {
		t.Fatalf("Import: err=%v imported=%d skipped=%d", err, imported, skipped)
	}

	conns, err := connections.NewStore(dstDB.DB).ListByPlatform(ctx, "github", "default")
	if err != nil || len(conns) != 1 {
		t.Fatalf("ListByPlatform: %v len=%d", err, len(conns))
	}
	if conns[0].ID != "conn-old" {
		t.Fatalf("expected existing ID conn-old, got %q", conns[0].ID)
	}
	if conns[0].Data["expires_at"] != "2030-01-01T00:00:00Z" {
		t.Fatalf("expected expires_at preserved, got %+v", conns[0].Data)
	}
	if conns[0].Data["access_token"] != "NEW-TOKEN" {
		t.Fatalf("expected imported secret NEW-TOKEN to win over OLD-TOKEN, got %+v", conns[0].Data)
	}
}

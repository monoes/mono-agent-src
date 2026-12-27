package secret

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/cli/revealgate"
	"github.com/monoes/mono-agent/internal/connections"
	"github.com/monoes/mono-agent/internal/secrets"

	"github.com/spf13/cobra"
)

func (d Deps) newSecretExportCmd() *cobra.Command {
	var output string
	var force bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export the vault to an encrypted file, protected by a freshly generated passphrase",
		Example: `  monoagentcli secret export
  monoagentcli secret export --output ./my-vault.json.enc`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// The file and the passphrase it prints are every secret.
			if err := revealgate.Refuse("secret export"); err != nil {
				return err
			}
			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.DB.Close()

			profileID := d.ProfileID()
			if profileID == "" {
				return ErrProfileRequired
			}

			path := output
			if path == "" {
				path = fmt.Sprintf("vault-export-%s.json.enc", time.Now().UTC().Format("20060102-150405"))
			}

			if !force {
				if _, err := os.Lstat(path); err == nil {
					return clicore.InvalidInput("%s already exists; pass --force to overwrite it or name another --output", path)
				}
			}
			passphrase, err := secrets.GenerateExportPassword()
			if err != nil {
				return fmt.Errorf("generating export passphrase: %w", err)
			}
			data, exported, skipped, err := secrets.Export(cmd.Context(), db.DB, profileID, passphrase)
			if err != nil {
				return fmt.Errorf("exporting vault: %w", err)
			}
			if err := writeExportFile(path, data, force); err != nil {
				return err
			}

			fmt.Fprintf(os.Stderr, "Vault exported to %s\n", path)
			fmt.Fprintf(os.Stderr, "Passphrase (save this now, it will not be shown again): %s\n", passphrase)
			fmt.Fprintf(os.Stderr, "Exported %d, skipped %d that could not be decrypted.\n", exported, skipped)

			if d.JSONOutput() {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]interface{}{"path": path, "passphrase": passphrase, "exported": exported, "skipped": skipped})
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite the output file when it already exists")
	cmd.Flags().StringVar(&output, "output", "", "Output file path (default: vault-export-<timestamp>.json.enc in the current directory)")
	return cmd
}

// writeExportFile writes the encrypted export 0600. An existing file is left alone
// unless force: the O_EXCL create also holds against one that appeared since the check.
func writeExportFile(path string, data []byte, force bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return clicore.InvalidInput("%s already exists; pass --force to overwrite it or name another --output", path)
		}
		return fmt.Errorf("writing export file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return fmt.Errorf("writing export file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing export file: %w", err)
	}
	return nil
}

func (d Deps) newSecretImportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "import <file>",
		Short:   "Import entries from an encrypted vault export file",
		Args:    cobra.ExactArgs(1),
		Example: `  monoagentcli secret import ./my-vault.json.enc`,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := args[0]
			data, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("reading export file: %w", err)
			}

			fmt.Fprint(os.Stderr, "Passphrase: ")
			secrets.MarkStdinConsumed()
			reader := bufio.NewReader(os.Stdin)
			line, err := reader.ReadString('\n')
			if err != nil {
				return fmt.Errorf("reading passphrase from stdin: %w", err)
			}
			if !clicore.StdinIsTerminal() {
				// Nothing echoed the line's end: what follows starts a line of its own.
				fmt.Fprintln(os.Stderr)
			}
			passphrase := strings.TrimRight(line, "\r\n")

			db, err := d.OpenDB()
			if err != nil {
				return fmt.Errorf("initializing database: %w", err)
			}
			defer db.DB.Close()

			profileID := d.ProfileID()
			if profileID == "" {
				return ErrProfileRequired
			}

			imported, skipped, err := secrets.Import(writeCtx(cmd.Context()), db.DB, profileID, passphrase, data,
				rematerializeConnection, rematerializeSession)
			if err != nil {
				return fmt.Errorf("importing vault: %w", err)
			}

			if d.JSONOutput() {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]int{"imported": imported, "skipped": skipped})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Imported %d, skipped %d (already in the vault, or held back).\n", imported, skipped)
			return nil
		},
	}
	return cmd
}

// isConnectionSecretField reports whether key is a credential-bearing field
// for platform/method (mirroring connections.splitSecretFields) so
// rematerializeConnection never copies an old row's secrets over a newly
// imported vault entry.
func isConnectionSecretField(platform string, method connections.AuthMethod, key string) bool {
	if method == connections.MethodOAuth {
		return key == "access_token" || key == "refresh_token"
	}
	def, ok := connections.Get(platform)
	if !ok {
		return false
	}
	for _, f := range def.Fields[method] {
		if f.Secret && f.Key == key {
			return true
		}
	}
	return false
}

// matchExistingConnection finds a pre-existing, unclaimed connection row for
// the imported entry. Rows created or already updated during this import batch
// (secrets.IsImportClaimed) are never matched, so two imported connections
// sharing a generic label (e.g. two MySQL DSNs) stay distinct.
func matchExistingConnection(ctx context.Context, existing []connections.Connection, accountID, label string) *connections.Connection {
	if accountID != "" {
		var acctOnly *connections.Connection
		for i := range existing {
			e := &existing[i]
			if secrets.IsImportClaimed(ctx, e.ID) {
				continue
			}
			if e.AccountID == accountID {
				if e.Label == label {
					return e
				}
				if acctOnly == nil {
					acctOnly = e
				}
			}
		}
		if acctOnly != nil {
			return acctOnly
		}
	}
	if label != "" {
		for i := range existing {
			e := &existing[i]
			if secrets.IsImportClaimed(ctx, e.ID) {
				continue
			}
			if e.Label == label && (accountID == "" || e.AccountID == "") {
				return e
			}
		}
	}
	return nil
}

// rematerializeConnection reconnects an imported vault entry to a
// connections row on this machine, matching only pre-existing unclaimed rows
// by platform+account_id/label and preserving non-secret settings without
// overwriting the newly imported vault secrets.
func rematerializeConnection(ctx context.Context, db *sql.DB, profileID, vaultID, name string, meta map[string]string) error {
	if meta["platform"] == "" {
		return nil
	}
	store := connections.NewStore(db)
	existing, err := store.ListByPlatform(ctx, meta["platform"], profileID)
	if err != nil {
		return fmt.Errorf("checking for an existing connection: %w", err)
	}
	method := connections.AuthMethod(meta["method"])
	conn := &connections.Connection{
		Platform:  meta["platform"],
		Method:    method,
		Label:     meta["label"],
		AccountID: meta["account_id"],
		ProfileID: profileID,
		VaultRef:  vaultID,
		Data:      map[string]interface{}{},
	}
	if matched := matchExistingConnection(ctx, existing, meta["account_id"], meta["label"]); matched != nil {
		conn.ID = matched.ID
		existingConn, getErr := store.Get(ctx, matched.ID)
		if getErr != nil {
			return fmt.Errorf("loading the existing connection to preserve its data: %w", getErr)
		}
		if existingConn != nil {
			for k, v := range existingConn.Data {
				if !isConnectionSecretField(conn.Platform, conn.Method, k) {
					conn.Data[k] = v
				}
			}
		}
	}
	if rawData := meta["data_json"]; rawData != "" {
		var exportedData map[string]interface{}
		if err := json.Unmarshal([]byte(rawData), &exportedData); err == nil {
			for k, v := range exportedData {
				if !isConnectionSecretField(conn.Platform, conn.Method, k) {
					conn.Data[k] = v
				}
			}
		}
	}
	if err := store.Save(ctx, conn); err != nil {
		return err
	}
	secrets.MarkImportClaimed(ctx, conn.ID)
	if meta["oauth_client_id"] != "" {
		if existingID, _ := store.GetOAuthClient(ctx, conn.Platform, profileID); existingID == "" {
			if err := store.SaveOAuthClient(ctx, conn.Platform, profileID, meta["oauth_client_id"], meta["oauth_client_secret"]); err != nil {
				return fmt.Errorf("saving oauth client credentials: %w", err)
			}
		}
	}
	return nil
}

// rematerializeSession reconnects an imported vault entry (which already
// holds the actual cookie jar as its "cookies" field) to a crawler_sessions
// row, matched by platform+username, mirroring the UPDATE-then-INSERT
// upsert upsertSessionRow (login.go) uses.
func rematerializeSession(ctx context.Context, db *sql.DB, profileID, vaultID, name string, meta map[string]string) error {
	expiry := time.Now().Add(30 * 24 * time.Hour)
	res, err := db.ExecContext(ctx,
		`UPDATE crawler_sessions SET vault_ref = ?, expiry = ? WHERE username = ? AND platform = ? AND profile_id = ?`,
		vaultID, expiry, meta["username"], meta["platform"], profileID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = db.ExecContext(ctx,
			`INSERT INTO crawler_sessions (username, platform, cookies_json, vault_ref, expiry, profile_id) VALUES (?, ?, '', ?, ?, ?)`,
			meta["username"], meta["platform"], vaultID, expiry, profileID)
	}
	return err
}

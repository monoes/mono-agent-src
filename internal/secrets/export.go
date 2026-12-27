package secrets

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	exportFormat  = "monoagent-vault-export"
	exportVersion = 1

	argon2Time    = 3
	argon2Memory  = 64 * 1024 // KiB
	argon2Threads = 4
	argon2KeyLen  = 32

	exportSaltSize  = 16
	exportRandBytes = 16
)

// crockfordAlphabet excludes visually ambiguous characters (I, L, O, U) so a
// human transcribing the generated passphrase by hand is less likely to
// make a mistake — the standard Crockford Base32 alphabet.
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var crockfordEncoding = base32.NewEncoding(crockfordAlphabet).WithPadding(base32.NoPadding)

// exportEnvelope is the on-disk JSON container written by Export and read
// by Import. Binary fields are base64 via encoding/json's []byte handling.
type exportEnvelope struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	KDF        string `json:"kdf"`
	Salt       []byte `json:"salt"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

// exportEntry is one vault entry inside the encrypted payload. id/seq are
// deliberately omitted — Import always allocates fresh ones. Meta carries
// the non-secret columns of a system-managed entry's linked row
// (connections/crawler_sessions) — see systemMetaColumns —
// so Import can re-materialize that row on the destination machine, not
// just the vault entry. Empty/omitted for "secret"/"login" kind entries.
type exportEntry struct {
	Kind      string            `json:"kind"`
	Name      string            `json:"name"`
	Username  string            `json:"username"`
	URL       string            `json:"url"`
	Notes     string            `json:"notes"`
	Fields    map[string]string `json:"fields"`
	Meta      map[string]string `json:"meta,omitempty"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
}

type exportPayload struct {
	ExportedAt string        `json:"exported_at"`
	ProfileID  string        `json:"profile_id"`
	Entries    []exportEntry `json:"entries"`
}

// systemMetaColumns lists, per system kind, which non-secret columns of the
// linked table to carry in an export's Meta — exactly what each kind's
// RematerializeFunc (wired up in cmd/monoagentcli/secret_export.go) needs
// to reconstruct that row on another machine.
var systemMetaColumns = map[string][]string{
	"connection": {"platform", "method", "label", "account_id"},
	"session":    {"platform", "username"},
}

// systemMeta reads the non-secret metadata columns for a system-managed
// entry's linked row, by raw SQL against the literal table name (see
// systemTableForKind in system.go) — internal/secrets never imports
// internal/connections, so it cannot ask that package to do
// this for it. Returns nil (not an error) if there is no linked row, which
// simply means the exported entry carries no Meta.
//
// For "connection" entries, systemMeta also exports the decrypted non-secret
// connections.data JSON (as meta["data_json"]) and any stored per-profile
// OAuth client credentials (as meta["oauth_client_id"] / meta["oauth_client_secret"])
// so connections restore with their hosts, ports, expires_at, and refresh
// credentials intact. Everything in Meta lives inside the encrypted export
// payload.
func systemMeta(ctx context.Context, db *sql.DB, profileID, kind, vaultID string) map[string]string {
	table, ok := systemTableForKind[kind]
	if !ok {
		return nil
	}
	cols, ok := systemMetaColumns[kind]
	if !ok {
		return nil
	}
	q := fmt.Sprintf(`SELECT %s FROM %s WHERE vault_ref = ?`, strings.Join(cols, ", "), table)
	row := db.QueryRowContext(ctx, q, vaultID)
	vals := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := row.Scan(ptrs...); err != nil {
		return nil
	}
	meta := make(map[string]string, len(cols)+3)
	for i, c := range cols {
		if s, ok := vals[i].(string); ok {
			meta[c] = s
		}
	}
	if kind == "connection" {
		var rawData sql.NullString
		if err := db.QueryRowContext(ctx, `SELECT data FROM connections WHERE vault_ref = ?`, vaultID).Scan(&rawData); err == nil && rawData.Valid && rawData.String != "" {
			if plain, decErr := DecryptBlob(ctx, db, profileID, rawData.String); decErr == nil && len(plain) > 0 {
				var obj map[string]interface{}
				if json.Unmarshal(plain, &obj) == nil && len(obj) > 0 {
					meta["data_json"] = string(plain)
				}
			}
		}
		if meta["method"] == "oauth" && meta["platform"] != "" && profileID != "" {
			var clientID, encSecret string
			if err := db.QueryRowContext(ctx,
				`SELECT client_id, client_secret FROM platform_oauth_credentials WHERE platform = ? AND profile_id = ?`,
				meta["platform"], profileID).Scan(&clientID, &encSecret); err == nil && clientID != "" {
				meta["oauth_client_id"] = clientID
				if encSecret != "" {
					if plain, decErr := DecryptBlob(ctx, db, profileID, encSecret); decErr == nil {
						meta["oauth_client_secret"] = string(plain)
					}
				}
			}
		}
	}
	return meta
}

// GenerateExportPassword returns a fresh random passphrase for protecting
// one export file: 16 bytes from crypto/rand, Crockford base32-encoded
// (~26 chars, no ambiguous characters) and dash-grouped in blocks of 4 for
// readability.
func GenerateExportPassword() (string, error) {
	raw := make([]byte, exportRandBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("secrets.GenerateExportPassword: %w", err)
	}
	encoded := crockfordEncoding.EncodeToString(raw)
	var grouped strings.Builder
	for i, r := range encoded {
		if i > 0 && i%4 == 0 {
			grouped.WriteByte('-')
		}
		grouped.WriteRune(r)
	}
	return grouped.String(), nil
}

// Export builds the encrypted export payload for every entry under
// profileID, protected by passphrase. Returns the JSON bytes to write to a
// file (see exportEnvelope), plus how many entries made it into the
// payload. An entry that fails to decrypt (e.g. an unmigrated legacy row —
// see MigrateFieldsToKV — or otherwise corrupted ciphertext) is logged to
// stderr and skipped rather than aborting the whole export, mirroring
// Import's and MigrateFieldsToKV's per-entry failure handling.
func Export(ctx context.Context, db *sql.DB, profileID, passphrase string) (data []byte, exported, skipped int, err error) {
	entries, err := List(ctx, db, profileID)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("secrets.Export: listing entries: %w", err)
	}

	payload := exportPayload{
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		ProfileID:  profileID,
	}
	for _, e := range entries {
		fields, notes, decErr := DecryptFields(ctx, db, profileID, e.ID)
		if decErr != nil {
			fmt.Fprintf(os.Stderr, "warning: skipping export of %q: %v\n", e.Name, decErr)
			skipped++
			continue
		}
		payload.Entries = append(payload.Entries, exportEntry{
			Kind: e.Kind, Name: e.Name, Username: e.Username, URL: e.URL,
			Notes: notes, Fields: fields, Meta: systemMeta(ctx, db, profileID, e.Kind, e.ID),
			CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
		})
		exported++
	}

	out, err := sealExport(payload, passphrase)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("secrets.Export: %w", err)
	}
	return out, exported, skipped, nil
}

// sealExport encrypts payload under passphrase into the exportEnvelope JSON
// that Import reads.
func sealExport(payload exportPayload, passphrase string) ([]byte, error) {
	plaintext, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshaling payload: %w", err)
	}

	salt := make([]byte, exportSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generating salt: %w", err)
	}
	key := argon2.IDKey([]byte(passphrase), salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	ciphertext, nonce, err := Encrypt(key, plaintext)
	if err != nil {
		return nil, fmt.Errorf("encrypting: %w", err)
	}

	envelope := exportEnvelope{
		Format: exportFormat, Version: exportVersion, KDF: "argon2id",
		Salt: salt, Nonce: nonce, Ciphertext: ciphertext,
	}
	out, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshaling envelope: %w", err)
	}
	return out, nil
}

type importClaimedKey struct{}

// MarkImportClaimed records a linked row ID (such as a connections.id) that
// has already been created or updated during the current Import call so later
// entries in the same batch never collide with or overwrite it.
func MarkImportClaimed(ctx context.Context, id string) {
	if id == "" {
		return
	}
	if m, ok := ctx.Value(importClaimedKey{}).(map[string]bool); ok {
		m[id] = true
	}
}

// IsImportClaimed reports whether id was already created or updated by an
// earlier entry in the current Import call.
func IsImportClaimed(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	if m, ok := ctx.Value(importClaimedKey{}).(map[string]bool); ok {
		return m[id]
	}
	return false
}

// RematerializeFunc reconstructs the linked row for one system-managed
// vault entry (kind "connection" or "session") on the importing machine —
// inserting a new connections/crawler_sessions row (or upserting an
// existing one matched by natural key: platform+label for connections,
// platform+username for sessions) with vault_ref set to vaultID.
// internal/secrets cannot do this itself (it would need to import
// internal/connections, which already imports internal/secrets); the real
// implementations are wired up by cmd/monoagentcli/secret_export.go, the
// only real caller of Import, where both packages are importable together. A nil func simply skips rematerializing that kind — the vault
// entry itself still imports.
type RematerializeFunc func(ctx context.Context, db *sql.DB, profileID, vaultID, name string, meta map[string]string) error

// Import decrypts fileData (an exportEnvelope produced by Export) with
// passphrase and adds every entry to profileID, skipping any whose name
// already exists there, and ReservedEntry unless ctx allows writing it
// (AllowReservedWrite); both count as skipped. A per-entry failure other than a name collision is
// logged to stderr and skipped, not fatal to the batch. For a
// system-managed entry that imports successfully, the matching
// rematerializeConnection/rematerializeSession callback is invoked to reconstruct its linked row too; a rematerialize
// failure is logged and skipped like any other per-entry failure — the
// vault entry itself is not rolled back. An entry of the retired
// "ai_provider" kind (from an export made before AI providers were removed,
// or a RetireAIProviderEntries backup) is imported as a plain "secret"
// entry, with a notice, so its key stays recoverable.
func Import(ctx context.Context, db *sql.DB, profileID, passphrase string, fileData []byte,
	rematerializeConnection, rematerializeSession RematerializeFunc,
) (imported, skipped int, err error) {
	var envelope exportEnvelope
	if err := json.Unmarshal(fileData, &envelope); err != nil {
		return 0, 0, fmt.Errorf("secrets.Import: not a valid vault export file: %w", err)
	}
	if envelope.Format != exportFormat {
		return 0, 0, fmt.Errorf("secrets.Import: unrecognized export format %q", envelope.Format)
	}
	// The KDF parameters are fixed constants in this package, not carried in
	// the file — so a file claiming a different version or KDF would be
	// decrypted with the wrong key schedule and fail confusingly (or worse,
	// some day silently). Reject it up front instead.
	if envelope.Version != exportVersion || envelope.KDF != "argon2id" {
		return 0, 0, fmt.Errorf("secrets.Import: unsupported export version %d / KDF %q (want version %d, argon2id)", envelope.Version, envelope.KDF, exportVersion)
	}

	key := argon2.IDKey([]byte(passphrase), envelope.Salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	plaintext, decErr := Decrypt(key, envelope.Ciphertext, envelope.Nonce)
	if decErr != nil {
		return 0, 0, fmt.Errorf("secrets.Import: incorrect passphrase or corrupted file")
	}

	var payload exportPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return 0, 0, fmt.Errorf("secrets.Import: decrypted payload is not valid: %w", err)
	}

	existing, err := List(ctx, db, profileID)
	if err != nil {
		return 0, 0, fmt.Errorf("secrets.Import: listing existing entries: %w", err)
	}
	existingNames := make(map[string]bool, len(existing))
	for _, e := range existing {
		existingNames[e.Name] = true
	}

	ctx = context.WithValue(ctx, importClaimedKey{}, make(map[string]bool))

	rematerializers := map[string]RematerializeFunc{
		"connection": rematerializeConnection,
		"session":    rematerializeSession,
	}

	for _, entry := range payload.Entries {
		if existingNames[entry.Name] {
			skipped++
			continue
		}
		kind := entry.Kind
		if kind == retiredAIProviderKind {
			kind = "secret"
			fmt.Fprintf(os.Stderr, "note: %q was an AI provider key; AI providers were removed (AI now runs through local agents via monomind), so it was imported as a plain secret\n", entry.Name)
		}
		id, err := addEntry(ctx, db, profileID, kind, entry.Name, entry.Fields, entry.Username, entry.URL, entry.Notes)
		if errors.Is(err, ErrReservedEntry) {
			// Held back, and counted with the entries left as they were.
			fmt.Fprintf(os.Stderr, "note: %q was not imported: %v\n", entry.Name, err)
			skipped++
			continue
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: skipping import of %q: %v\n", entry.Name, err)
			skipped++
			continue
		}
		existingNames[entry.Name] = true

		if rematerialize := rematerializers[kind]; rematerialize != nil {
			if err := rematerialize(ctx, db, profileID, id, entry.Name, entry.Meta); err != nil {
				fmt.Fprintf(os.Stderr, "warning: imported %q but failed to reconnect it: %v\n", entry.Name, err)
				skipped++
				continue
			}
		}
		imported++
	}
	return imported, skipped, nil
}

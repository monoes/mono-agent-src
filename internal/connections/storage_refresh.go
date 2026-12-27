package connections

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/monoes/mono-agent/internal/logging"
	"github.com/monoes/mono-agent/internal/profiledir"
	"github.com/monoes/mono-agent/internal/secrets"
)

// The oauth_refresh_locks table (migration 095) backs RefreshToken's
// cross-process lock. The connections DB is shared (by file path) across
// the CLI, the daemon, and the GUI, each their own OS process with their own in-memory Store — a
// Go-level mutex only ever serializes goroutines inside one of them. Two
// processes resolving the same stale connection at once would otherwise both
// exchange the same stored refresh_token; providers that rotate single-use
// refresh tokens invalidate the loser's exchange, permanently breaking the
// connection. Coordinating through this table (which every process reads
// and writes through the same SQLite file) closes that gap.
//
// refreshLockStaleAfter bounds how long a lock row is honored before it's
// considered abandoned (its holder crashed or was killed mid-refresh) and
// safe to steal. Must exceed the worst-case token exchange (up to two 30s
// HTTP requests for Microsoft audience fallback plus refreshSaveTimeout).
// A var so tests can pin it; production code never changes it.
var refreshLockStaleAfter = 90 * time.Second

// refreshLockWaitTimeout is how long a caller that lost the race waits for
// the current holder to finish before giving up and just using whatever is
// on file — a real exchange completes in well under this.
// A var so tests can pin it; production code never changes it.
var refreshLockWaitTimeout = 5 * time.Second

// ensureFreshToken checks if an OAuth token is expired and refreshes it using
// the stored refresh_token. Returns the (possibly refreshed) connection.
// Best-effort: any refresh failure is swallowed and the caller gets back the
// connection as-is (its existing, possibly-stale token) rather than an error,
// since callers on this path just want a usable connection to proceed with.
// Use RefreshToken instead when the caller needs to know whether it worked.
func (s *Store) ensureFreshToken(ctx context.Context, conn *Connection) (*Connection, error) {
	expiresStr, _ := conn.Data["expires_at"].(string)
	if expiresStr == "" {
		return conn, nil // Not an OAuth connection or no expiry — use as-is.
	}
	expiresAt, err := time.Parse(time.RFC3339, expiresStr)
	if err != nil {
		return conn, nil // Can't parse — use as-is.
	}
	// Token still valid for at least 60 more seconds.
	if time.Now().UTC().Before(expiresAt.Add(-60 * time.Second)) {
		return conn, nil
	}
	if err := s.RefreshToken(ctx, conn); err != nil {
		logging.FromContext(ctx).Warn("connections: OAuth token refresh failed",
			"connection_id", conn.ID, "platform", conn.Platform, "err", err)
	}
	return conn, nil
}

// RefreshToken performs a refresh_token exchange for conn (regardless of
// whether its access_token has actually expired yet), persists the result,
// and reports exactly why it failed when it does — used by `connect refresh`
// and anywhere else that needs real feedback instead of a silent no-op.
func (s *Store) RefreshToken(ctx context.Context, conn *Connection) error {
	// Serialize refreshes across every process sharing this DB (CLI, daemon,
	// GUI) so overlapping resolvers don't each exchange the same stored
	// refresh_token. A caller that loses the race waits briefly for the
	// winner to finish, then re-reads and uses whatever it produced instead
	// of racing a second exchange of the same (possibly now-rotated) token.
	if conn.ID != "" {
		prevAccess, _ := conn.Data["access_token"].(string)
		prevExpires, _ := conn.Data["expires_at"].(string)
		lockVal, acquired, err := s.acquireRefreshLock(ctx, conn.ID)
		if err != nil {
			return fmt.Errorf("acquiring refresh lock: %w", err)
		}
		if !acquired {
			latest, gerr := s.Get(ctx, conn.ID, conn.ProfileID)
			if gerr == nil && latest != nil && tokenWasUpdated(prevAccess, prevExpires, latest.Data) {
				*conn = *latest
				return nil
			}
			return fmt.Errorf("refresh lock for connection %s is held by another process and token was not updated", conn.ID)
		}
		defer s.releaseRefreshLock(context.WithoutCancel(ctx), conn.ID, lockVal)

		// Re-read the latest tokens: a refresh that completed in another
		// process between our caller's Get and our lock acquisition may have
		// rotated the refresh_token, and exchanging the now-consumed one
		// would permanently break the connection.
		if latest, err := s.Get(ctx, conn.ID, conn.ProfileID); err == nil && latest != nil && latest.Data != nil {
			conn.Data = latest.Data
			conn.VaultRef = latest.VaultRef
		}
	}

	refreshToken, _ := conn.Data["refresh_token"].(string)
	if refreshToken == "" {
		return fmt.Errorf("no refresh_token stored for this connection — reconnect with the full OAuth flow instead")
	}

	p, ok := Get(conn.Platform)
	if !ok || p.OAuth == nil {
		return fmt.Errorf("platform %q has no OAuth config", conn.Platform)
	}

	cfg, err := tailorOAuth(*p.OAuth, conn.Data)
	if err != nil {
		return err
	}
	cfg.PlatformID = p.ID
	// Load client credentials from platform_oauth_credentials table (scoped
	// per profile — two connections for the same platform under different
	// profiles may need different Azure/OAuth app registrations), then fall
	// back to env vars.
	credProfileID := conn.ProfileID
	if credProfileID == "" {
		return profiledir.ErrNoProfile
	}
	// Umbrella platforms also fall back to their per-product clients.
	if id, sec := s.lookupOAuthClient(ctx, p.ID, credProfileID); id != "" {
		cfg.ClientID, cfg.ClientSecret = id, sec
	}
	envPrefix := oauthEnvPrefix(p.ID)
	if cfg.ClientID == "" {
		return fmt.Errorf("missing OAuth client credentials for %q profile %q — run `monoagentcli connect set-oauth-client %s --client-id <id> [--client-secret <secret>]` or set %sCLIENT_ID", p.ID, credProfileID, p.ID, envPrefix)
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", cfg.ClientID)
	form.Set("client_secret", cfg.ClientSecret)

	if err := ctx.Err(); err != nil {
		return err
	}

	body, status, err := PostTokenRequestWithAudienceFallback(cfg.PlatformID, cfg.TokenURL, form)
	if err != nil {
		return fmt.Errorf("token request: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("token endpoint returned %d: %s", status, string(body))
	}

	var result OAuthResult
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("decode token response: %w", err)
	}
	_ = json.Unmarshal(body, &result.Extra)
	if result.AccessToken == "" {
		return fmt.Errorf("token response missing access_token")
	}

	// Update connection data with new tokens.
	copyTokenFields(conn.Data, cfg.TokenFields, result.Extra)
	conn.Data["access_token"] = result.AccessToken
	conn.Data["token_type"] = result.TokenType
	if result.RefreshToken != "" {
		conn.Data["refresh_token"] = result.RefreshToken
	}
	if result.ExpiresIn > 0 {
		conn.Data["expires_at"] = time.Now().UTC().Add(time.Duration(result.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	if IsUmbrella(getStr(conn.Data, "oauth_platform")) && result.Scope != "" {
		conn.Data["scope"] = result.Scope
	}
	conn.Status = "active"

	return s.saveRefreshed(ctx, conn)
}

// refreshSaveTimeout bounds how long saveRefreshed waits to persist rotated
// OAuth tokens after the token exchange has already succeeded.
var refreshSaveTimeout = 10 * time.Second

// saveRefreshed persists rotated OAuth tokens using a context detached from
// caller cancellation so a mid-refresh cancel cannot drop a single-use refresh
// token that the provider has already rotated, retrying briefly on SQLITE_BUSY.
func (s *Store) saveRefreshed(ctx context.Context, conn *Connection) error {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshSaveTimeout)
	defer cancel()

	backoffs := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}
	var err error
	for attempt := 0; ; attempt++ {
		err = s.Save(saveCtx, conn)
		if err == nil || !isSQLiteBusyError(err) || attempt >= len(backoffs) {
			return err
		}
		select {
		case <-saveCtx.Done():
			return err
		case <-time.After(backoffs[attempt]):
		}
	}
}

func isSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked")
}

// tokenWasUpdated reports whether latest carries a newer token than the
// caller had before waiting on the refresh lock.
func tokenWasUpdated(prevAccess, prevExpires string, latest map[string]interface{}) bool {
	if latest == nil {
		return false
	}
	newAccess, _ := latest["access_token"].(string)
	if newAccess != "" && newAccess != prevAccess {
		return true
	}
	newExpires, _ := latest["expires_at"].(string)
	if newExpires != "" && newExpires != prevExpires {
		nt, nerr := time.Parse(time.RFC3339, newExpires)
		if nerr == nil {
			pt, perr := time.Parse(time.RFC3339, prevExpires)
			if perr != nil || nt.After(pt) {
				return true
			}
		}
	}
	return false
}

// randomLockOwner returns a random hex identifier embedded in locked_at so a
// holder only deletes its own lock row on release.
func randomLockOwner() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// acquireRefreshLock atomically claims the refresh lock for connID, stealing
// it if the existing holder's lock has gone stale (crashed mid-refresh), and
// otherwise polling briefly for the current holder to release it. Returns
// ("", false, nil) if the lock is still held by someone else after
// refreshLockWaitTimeout.
func (s *Store) acquireRefreshLock(ctx context.Context, connID string) (string, bool, error) {
	deadline := time.Now().Add(refreshLockWaitTimeout)
	for {
		lockVal, acquired, err := s.tryAcquireRefreshLock(ctx, connID)
		if err != nil {
			return "", false, err
		}
		if acquired {
			return lockVal, true, nil
		}
		if time.Now().After(deadline) {
			return "", false, nil
		}
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// tryAcquireRefreshLock makes a single atomic attempt to claim connID's
// refresh lock. It succeeds if no lock row exists, or if the existing row is
// older than refreshLockStaleAfter (its holder is presumed dead). The
// locked_at value stores "<RFC3339>#<owner>", which preserves lexicographical
// timestamp ordering against RFC3339 staleBefore while uniquely identifying
// the lock owner on release.
func (s *Store) tryAcquireRefreshLock(ctx context.Context, connID string) (string, bool, error) {
	now := time.Now().UTC()
	staleBefore := now.Add(-refreshLockStaleAfter).Format(time.RFC3339)
	lockVal := now.Format(time.RFC3339) + "#" + randomLockOwner()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO oauth_refresh_locks (connection_id, locked_at) VALUES (?, ?)
		 ON CONFLICT(connection_id) DO UPDATE SET locked_at = excluded.locked_at
		 WHERE oauth_refresh_locks.locked_at < ?`,
		connID, lockVal, staleBefore)
	if err != nil {
		return "", false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if n > 0 {
		return lockVal, true, nil
	}
	return "", false, nil
}

// releaseRefreshLock drops connID's refresh lock only if it still belongs to
// lockVal, so a slow holder whose lock was stolen never deletes the new
// holder's lock.
func (s *Store) releaseRefreshLock(ctx context.Context, connID, lockVal string) {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM oauth_refresh_locks WHERE connection_id = ? AND locked_at = ?`, connID, lockVal)
}

// GetOAuthClient returns the OAuth app client_id/client_secret stored for
// platform under profileID (set via `connect set-oauth-client`, the GUI, or
// auto-persisted by a successful connect). Returns empty strings when none
// are stored (including when the table doesn't exist yet).
func (s *Store) GetOAuthClient(ctx context.Context, platform, profileID string) (clientID, clientSecret string) {
	if profileID == "" {
		return "", ""
	}
	var storedSecret string
	_ = s.db.QueryRowContext(ctx,
		`SELECT client_id, client_secret FROM platform_oauth_credentials WHERE platform = ? AND profile_id = ?`,
		platform, profileID,
	).Scan(&clientID, &storedSecret)
	if storedSecret != "" {
		// Decrypt; legacy plaintext rows pass through unchanged.
		if plain, err := secrets.DecryptBlob(ctx, s.db, profileID, storedSecret); err == nil {
			clientSecret = string(plain)
		}
	}
	return clientID, clientSecret
}

// SaveOAuthClient persists the OAuth app credentials for platform/profileID
// so silent token refresh keeps working in any later process without a
// MONOAGENT_<PLATFORM>_CLIENT_ID env var. Called automatically after every
// successful OAuth connect with whatever client credentials actually worked.
func (s *Store) SaveOAuthClient(ctx context.Context, platform, profileID, clientID, clientSecret string) error {
	if profileID == "" {
		return profiledir.ErrNoProfile
	}
	// Encrypt the client_secret under the vault envelope (same as connection
	// data); an empty secret (PKCE-only platforms) stays empty.
	encSecret := clientSecret
	if clientSecret != "" {
		enc, encErr := secrets.EncryptBlob(ctx, s.db, profileID, []byte(clientSecret))
		if encErr != nil {
			return fmt.Errorf("connections.SaveOAuthClient: encrypting secret: %w", encErr)
		}
		encSecret = enc
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO platform_oauth_credentials (platform, profile_id, client_id, client_secret, updated_at)
		 VALUES (?, ?, ?, ?, ?)`,
		platform, profileID, clientID, encSecret, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("connections.SaveOAuthClient: %w", err)
	}
	return nil
}

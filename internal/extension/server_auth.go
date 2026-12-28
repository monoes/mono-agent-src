package extension

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// authTimeout bounds how long a newly-upgraded socket has to send its auth
// frame before the server gives up and closes it.
const authTimeout = 5 * time.Second

// unauthorizedCloseCode is sent to a socket that fails the auth handshake,
// so the extension (which knows this code) can distinguish "wrong/missing
// token, needs pairing" from a generic disconnect.
const unauthorizedCloseCode = 4401

// profileForbiddenCloseCode is sent when a browser's token is valid, but it
// claims or runs a profile outside its allowed set. Using a distinct code
// lets the extension keep its valid token and surface the profile restriction
// instead of discarding the token and looping re-pairing.
const profileForbiddenCloseCode = 4403

// profileForbiddenReason formats a concise close reason (within WebSocket's
// 123-byte limit) naming the disallowed profiles and the exact CLI command.
func profileForbiddenReason(browserID string, disallowed []string) string {
	var msg string
	if browserID != "" && len(disallowed) > 0 {
		msg = fmt.Sprintf("profile not allowed: %s — run: monoagentcli extension browsers allow %s %s",
			strings.Join(disallowed, ", "), browserID, strings.Join(disallowed, " "))
	} else {
		msg = "this browser is not allowed to run one of its profiles"
	}
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return msg
}

// authFrame is the first message an extension socket must send after
// upgrade. Anything else — wrong type, wrong/missing token, or no message
// within authTimeout — gets the connection closed without ever being
// installed, so an unauthenticated client can never replace an
// already-authenticated one.
//
// Instance, Profile, Label and Version come from extension ≥1.5 (see
// chrome-extension/browser_binding.js). An older extension omits them and
// lands in the legacy slot; an older bridge ignores them.
type authFrame struct {
	Type     string `json:"type"`
	Token    string `json:"token"`
	Instance string `json:"instance,omitempty"`
	Profile  string `json:"profile,omitempty"`
	// Profiles is the whole set (extension >= 1.12.0, see SupportsProfileSets); Profile is its first.
	Profiles []string `json:"profiles,omitempty"`
	Label    string   `json:"label,omitempty"`
	Version  string   `json:"version,omitempty"`

	// tokenID is the per-browser token (browser_tokens.go) the socket
	// authenticated with; empty for the shared extension.token. Never on the wire.
	tokenID string
}

// handleWS upgrades an incoming HTTP request to a WebSocket connection and
// authenticates it before treating it as the extension connection. The
// control channel otherwise has no identity check beyond same-machine
// Origin (see checkOrigin) — any local process could open it and either
// receive privileged automation commands meant for the real extension or
// knock the real extension's connection out from under it.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.logger.Error().Err(err).Msg("websocket upgrade failed")
		return
	}
	conn.SetReadLimit(maxMessageSize)

	auth, ok := s.authenticate(conn)
	if !ok {
		_ = conn.Close()
		return
	}

	conn.SetReadDeadline(time.Now().Add(pongWait))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	// Only reached after authenticate succeeds, so an unauthenticated
	// socket never replaces anything.
	c := newExtConn(conn, auth, time.Now())
	s.dropDeletedBinding(c)
	installed := false
	if !c.whileAllowed(c.boundProfiles(), func() { installed = s.installConn(c) }) {
		c.closeProfileForbidden(profileForbiddenReason(c.tokenID, c.outsideAllowed(c.boundProfiles())))
		return
	}
	if !installed {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(unauthorizedCloseCode, "that browser instance is connected under another token"),
			time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}

	s.connOnce.Do(func() { close(s.connected) })
	s.logger.Info().Str("remote", conn.RemoteAddr().String()).Str("instance", c.id).
		Strs("profiles", c.boundProfiles()).Msg("extension connected")

	done := make(chan struct{})
	go s.pingLoop(c, done)
	s.readLoop(c)
	close(done)
}

// authenticate reads exactly one frame from a freshly-upgraded connection
// and requires it to be a well-formed authFrame carrying the current
// extension token, compared in constant time. It never installs the connection:
// callers are responsible for installing the connection only on a true
// result.
func (s *Server) authenticate(conn *websocket.Conn) (authFrame, bool) {
	conn.SetReadDeadline(time.Now().Add(authTimeout))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		s.noteAuthFailure()
		s.logger.Warn().Err(err).Msg("extension connection closed before authenticating")
		return authFrame{}, false
	}

	var auth authFrame
	ok := json.Unmarshal(msg, &auth) == nil && auth.Type == "auth"
	if ok {
		if subtle.ConstantTimeCompare([]byte(auth.Token), []byte(s.token)) == 1 {
			auth.tokenID = ""
		} else if b, found := pairedBrowserForToken(auth.Token); found {
			auth.tokenID = b.ID
			if reason := instanceMismatch(b, auth.Instance); reason != "" {
				return s.refuseAuth(conn, reason)
			}
			if disallowed := b.Outside(profilesFromWire(auth.Profiles, auth.Profile)); len(disallowed) > 0 {
				return s.refuseAuthCode(conn, profileForbiddenCloseCode, profileForbiddenReason(b.ID, disallowed))
			}
		} else {
			ok = false
		}
	}
	if !ok {
		return s.refuseAuth(conn, "unauthorized")
	}
	return auth, true
}

// instanceMismatch is why a per-browser token may not connect as instance:
// a token paired to one browser instance speaks only for it, and a token
// without a recorded instance may not take an instance another paired
// browser holds. Empty means allowed. (The shared extension.token picks its
// own instance; installConn still stops it displacing a per-browser socket.)
func instanceMismatch(b PairedBrowser, instance string) string {
	if b.Instance != "" {
		if instance != b.Instance {
			return "this token is paired to a different browser instance"
		}
		return ""
	}
	if other, held := PairedBrowserForInstance(instance); held && other.ID != b.ID {
		return "that browser instance is paired with another token"
	}
	return ""
}

// refuseAuth counts a failed handshake and closes the socket with 4401 and reason.
func (s *Server) refuseAuth(conn *websocket.Conn, reason string) (authFrame, bool) {
	return s.refuseAuthCode(conn, unauthorizedCloseCode, reason)
}

// refuseAuthCode counts a failed handshake and closes the socket with code and reason.
func (s *Server) refuseAuthCode(conn *websocket.Conn, code int, reason string) (authFrame, bool) {
	s.noteAuthFailure()
	s.logger.Warn().Int("code", code).Str("reason", reason).Msg("rejected extension connection")
	_ = conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason),
		time.Now().Add(time.Second))
	return authFrame{}, false
}

// revokeCheckInterval is how often a per-browser socket checks its token is still paired.
const revokeCheckInterval = 2 * time.Second

// pingLoop periodically pings one browser's socket so a dead peer is
// detected via the read deadline in handleWS/readLoop instead of hanging
// indefinitely.
func (s *Server) pingLoop(c *extConn, done <-chan struct{}) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	// A revoke is made by another process (the CLI), so the socket looks for
	// it often: a revoked browser loses its connection in seconds.
	revoked := time.NewTicker(revokeCheckInterval)
	defer revoked.Stop()
	for {
		select {
		case <-revoked.C:
			if c.tokenID != "" {
				if live := pairedBrowserIDs(); live != nil && !live[c.tokenID] {
					s.logger.Warn().Str("browser", c.tokenID).Msg("closing the socket of a revoked browser")
					c.closeUnauthorized("browser token revoked")
					return
				}
			}
			// The owner may have narrowed the allowed set since this socket opened.
			if disallowed := c.outsideAllowed(c.boundProfiles()); len(disallowed) > 0 {
				s.logger.Warn().Str("browser", c.tokenID).Msg("closing a socket that runs a profile outside its allowed set")
				c.closeProfileForbidden(profileForbiddenReason(c.tokenID, disallowed))
				return
			}
		case <-ticker.C:
			// Piggybacked on the ping: a capture whose chunks stopped
			// arriving has nobody waiting on it when it was the extension
			// flushing its queue, so something has to time it out.
			s.sweepCaptures()
			s.sweepRevoked()
			s.expireClaims()
			if err := c.ping(); err != nil {
				return
			}
		case <-done:
			return
		}
	}
}

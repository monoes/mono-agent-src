package connections

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestRefreshTokenPersistsRotatedTokenWhenContextCancelledMidExchange(t *testing.T) {
	ts := newHealthTokenServer(t)
	registerHealthPlatform(t, "health-cancel", ts.URL+"/token", "cid")
	db := newTestDB(t)
	s := NewStore(db)

	c := saveHealthOAuthConn(t, s, "health-cancel", map[string]interface{}{
		"access_token":  "old-access",
		"refresh_token": "old-refresh",
	})

	ctx, cancel := context.WithCancel(context.Background())
	ts.respond = func(w http.ResponseWriter, r *http.Request, n int) bool {
		// Simulate caller cancelling while the OAuth provider is answering
		// and rotating the single-use refresh token.
		cancel()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"rotated-access","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600}`)
		return true
	}

	if err := s.RefreshToken(ctx, c); err != nil {
		t.Fatalf("RefreshToken failed when caller cancelled mid-exchange: %v", err)
	}

	got, err := s.Get(context.Background(), c.ID, c.ProfileID)
	if err != nil || got == nil {
		t.Fatalf("Get after refresh: %v %v", got, err)
	}
	if got.Data["refresh_token"] != "rotated-refresh" {
		t.Errorf("stored refresh_token = %v, want rotated-refresh", got.Data["refresh_token"])
	}
	if got.Data["access_token"] != "rotated-access" {
		t.Errorf("stored access_token = %v, want rotated-access", got.Data["access_token"])
	}
}

func TestRefreshTokenSkipsExchangeWhenContextAlreadyCancelled(t *testing.T) {
	ts := newHealthTokenServer(t)
	registerHealthPlatform(t, "health-precancel", ts.URL+"/token", "cid")
	db := newTestDB(t)
	s := NewStore(db)

	c := saveHealthOAuthConn(t, s, "health-precancel", map[string]interface{}{
		"access_token":  "old-access",
		"refresh_token": "old-refresh",
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := s.RefreshToken(ctx, c); err == nil {
		t.Fatal("RefreshToken with already-cancelled ctx succeeded, want error")
	}
	if ts.calls() != 0 {
		t.Errorf("token endpoint calls = %d, want 0", ts.calls())
	}
}

package nodemgr

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// A releaser's key that has since expired still vouches for what it signed
// while it was valid, as gpg checks it; what it signed after expiring, a
// signature dated ahead of this machine's clock, and anything signed by a
// revoked key are refused.
func TestVerifyChecksTheKeyAtTheSignaturesDate(t *testing.T) {
	born := time.Now().Add(-30 * 24 * time.Hour)
	at := func(t0 time.Time) *packet.Config {
		return &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Time: func() time.Time { return t0 }, KeyLifetimeSecs: 7 * 24 * 3600}
	}
	releaser, err := openpgp.NewEntity("test releaser", "", "test@example.invalid", at(born))
	if err != nil {
		t.Fatal(err)
	}
	keys := openpgp.EntityList{releaser}
	const text = "abc  node-v24.1.0-linux-x64.tar.gz\n"
	signAt := func(t0 time.Time) []byte {
		var buf bytes.Buffer
		w, err := clearsign.Encode(&buf, releaser.PrivateKey, at(t0))
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(text))
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	if _, err := verifySums(signAt(born.Add(24*time.Hour)), keys); err != nil {
		t.Fatalf("signed while the key was valid: %v", err)
	}
	if _, err := verifySums(signAt(born.Add(10*24*time.Hour)), keys); err == nil {
		t.Fatal("signed after the key expired, and verified")
	}
	if _, err := verifySums(signAt(time.Now().Add(48*time.Hour)), keys); err == nil {
		t.Fatal("dated in the future, and verified")
	}
	before := signAt(born.Add(24 * time.Hour))
	if err := releaser.RevokeKey(packet.KeySuperseded, "retired", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := verifySums(before, keys); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("signed by a key revoked since: %v", err)
	}
}

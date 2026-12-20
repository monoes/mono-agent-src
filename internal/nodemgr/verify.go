package nodemgr

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

// releaseKeys are the Node.js releasers' public keys, pinned from
// github.com/nodejs/release-keys (see the header of the file for the
// commit). A release's SHASUMS256.txt.asc must be signed by one of them, so
// the checksums, and through them the archive, are authentic and not only
// uncorrupted: a mirror or a hijacked nodejs.org cannot hand out a Node of
// its own.
//
//go:embed keys/release-keys.asc
var releaseKeys []byte

var (
	keyringOnce sync.Once
	keyring     openpgp.EntityList
	keyringErr  error
)

// ReleaseKeyring parses the embedded release keys once.
func ReleaseKeyring() (openpgp.EntityList, error) {
	keyringOnce.Do(func() { keyring, keyringErr = parseKeyBlocks(releaseKeys) })
	return keyring, keyringErr
}

// parseKeyBlocks reads every armored public key block in data (the file is
// the concatenation of one block per key, which a single armor read would
// stop after the first of).
func parseKeyBlocks(data []byte) (openpgp.EntityList, error) {
	const begin = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	var out openpgp.EntityList
	for {
		i := bytes.Index(data, []byte(begin))
		if i < 0 {
			break
		}
		data = data[i:]
		next := bytes.Index(data[len(begin):], []byte(begin))
		block := data
		if next >= 0 {
			block, data = data[:len(begin)+next], data[len(begin)+next:]
		} else {
			data = nil
		}
		list, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(block))
		if err != nil {
			return nil, fmt.Errorf("reading a pinned Node release key: %w", err)
		}
		out = append(out, list...)
	}
	if len(out) == 0 {
		return nil, errors.New("no pinned Node release keys")
	}
	return out, nil
}

// verifySums checks a clearsigned SHASUMS256.txt.asc against keys and
// returns the signed text: only what the signature covers is trusted, not
// anything around it.
func verifySums(asc []byte, keys openpgp.EntityList) ([]byte, error) {
	block, _ := clearsign.Decode(asc)
	if block == nil {
		return nil, errors.New("SHASUMS256.txt.asc is not a clearsigned message")
	}
	sig, signer, err := openpgp.VerifyDetachedSignature(keys, bytes.NewReader(block.Bytes), block.ArmoredSignature.Body, nil)
	// A release keeps its signature after the releaser's key expires, as gpg
	// checks it: the key has to have been valid when the release was signed.
	// The library reports an expired key only once the signature itself and
	// the key's revocations have checked out.
	if errors.Is(err, pgperrors.ErrKeyExpired) && sig != nil && keyValidAt(signer, sig, time.Now()) {
		err = nil
	}
	if err != nil {
		return nil, fmt.Errorf("SHASUMS256.txt.asc is not signed by a Node.js release key: %w", err)
	}
	return block.Bytes, nil
}

// keyValidAt reports whether the key of e that made sig was valid on the
// date sig was made, by its current self-signatures, and whether sig and
// those self-signatures are themselves still valid now.
func keyValidAt(e *openpgp.Entity, sig *packet.Signature, now time.Time) bool {
	made := sig.CreationTime
	self, _ := e.PrimarySelfSignature()
	if self == nil || sig.IssuerKeyId == nil || sig.SigExpired(now) || self.SigExpired(now) ||
		e.PrimaryKey.KeyExpired(self, made) {
		return false
	}
	if *sig.IssuerKeyId == e.PrimaryKey.KeyId {
		return true
	}
	for _, k := range e.Subkeys {
		if k.PublicKey.KeyId != *sig.IssuerKeyId {
			continue
		}
		return k.Sig != nil && !k.Sig.SigExpired(now) &&
			(k.Sig.EmbeddedSignature == nil || !k.Sig.EmbeddedSignature.SigExpired(now)) &&
			!k.PublicKey.KeyExpired(k.Sig, made)
	}
	return false
}

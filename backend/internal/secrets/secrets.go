// Package secrets encrypts small values (such as OIDC client secrets) at rest
// with AES-256-GCM. The key comes from PROVOST_SECRET_KEY; during a rotation the
// old key(s) stay readable via PROVOST_SECRET_KEY_PREVIOUS until `provost rekey`
// has re-encrypted every stored secret under the new key.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

type Box struct {
	aead cipher.AEAD
	old  []cipher.AEAD
}

func derive(passphrase string) (cipher.AEAD, error) {
	if len(passphrase) < 24 {
		return nil, errors.New("secret keys must be at least 24 characters (try: openssl rand -base64 32)")
	}
	k := sha256.Sum256([]byte("provost/secrets/v1\x00" + passphrase))
	blk, err := aes.NewCipher(k[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// New derives a 256-bit key from a passphrase of at least 24 characters
// (generate one with `openssl rand -base64 32`). previous keys can still decrypt.
func New(passphrase string, previous ...string) (*Box, error) {
	g, err := derive(passphrase)
	if err != nil {
		return nil, err
	}
	b := &Box{aead: g}
	for _, p := range previous {
		o, err := derive(p)
		if err != nil {
			return nil, err
		}
		b.old = append(b.old, o)
	}
	return b, nil
}

// Seal returns nonce||ciphertext under the current key. aad binds the value to
// its owner (for example the provider id) so ciphertexts cannot be swapped
// between rows.
func (b *Box) Seal(plain, aad []byte) []byte {
	n := make([]byte, b.aead.NonceSize(), b.aead.NonceSize()+len(plain)+b.aead.Overhead())
	_, _ = rand.Read(n)
	return b.aead.Seal(n, n, plain, aad)
}

func open(a cipher.AEAD, sealed, aad []byte) ([]byte, error) {
	ns := a.NonceSize()
	if len(sealed) < ns {
		return nil, errors.New("secret is corrupt")
	}
	return a.Open(nil, sealed[:ns], sealed[ns:], aad)
}

// Open decrypts with the current key, then any previous key.
func (b *Box) Open(sealed, aad []byte) ([]byte, error) {
	plain, err := open(b.aead, sealed, aad)
	if err == nil {
		return plain, nil
	}
	for _, o := range b.old {
		if plain, e := open(o, sealed, aad); e == nil {
			return plain, nil
		}
	}
	return nil, err
}

// Rekey re-encrypts sealed under the current key. changed is false when it
// already was.
func (b *Box) Rekey(sealed, aad []byte) (out []byte, changed bool, err error) {
	if _, err := open(b.aead, sealed, aad); err == nil {
		return sealed, false, nil
	}
	plain, err := b.Open(sealed, aad)
	if err != nil {
		return nil, false, err
	}
	return b.Seal(plain, aad), true, nil
}

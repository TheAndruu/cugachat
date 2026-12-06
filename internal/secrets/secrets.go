// Package secrets encrypts small values (provider API keys) at rest with
// AES-256-GCM, keyed from the master secret supplied outside the data volume.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"

	"golang.org/x/crypto/hkdf"
)

type Box struct{ aead cipher.AEAD }

func New(master string) (*Box, error) {
	key := make([]byte, 32)
	// The label keeps the project's original name on purpose: changing it
	// would make every API key already encrypted with it unreadable.
	r := hkdf.New(sha256.New, []byte(master), nil, []byte("cougarchat provider-keys v1"))
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func (b *Box) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func (b *Box) Open(ciphertext []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(ciphertext) < n {
		return nil, errors.New("ciphertext too short")
	}
	pt, err := b.aead.Open(nil, ciphertext[:n], ciphertext[n:], nil)
	if err != nil {
		return nil, errors.New("cannot decrypt: was CUGACHAT_SECRET_KEY changed?")
	}
	return pt, nil
}

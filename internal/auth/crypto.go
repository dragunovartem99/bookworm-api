package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

// ErrCiphertext is returned when an encrypted token cannot be decrypted with
// the current key.
var ErrCiphertext = errors.New("cannot decrypt token")

// TokenCipher encrypts Lichess access tokens at rest with AES-256-GCM. The key
// is derived from SESSION_SECRET, so database backups alone never contain
// plaintext Lichess credentials.
type TokenCipher struct {
	aead cipher.AEAD
}

func NewTokenCipher(secret []byte) (*TokenCipher, error) {
	key := sha256.Sum256(append([]byte("bookworm-api token encryption:"), secret...))

	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	return &TokenCipher{aead: aead}, nil
}

func (c *TokenCipher) Encrypt(plaintext string) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}

	return c.aead.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

func (c *TokenCipher) Decrypt(data []byte) (string, error) {
	size := c.aead.NonceSize()
	if len(data) < size {
		return "", ErrCiphertext
	}

	plain, err := c.aead.Open(nil, data[:size], data[size:], nil)
	if err != nil {
		return "", ErrCiphertext
	}

	return string(plain), nil
}

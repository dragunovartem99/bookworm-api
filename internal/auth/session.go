// Package auth issues and checks session tokens and encrypts stored secrets.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrInvalidToken is returned for any token that is malformed, forged or expired.
var ErrInvalidToken = errors.New("invalid session token")

// Identity is the Lichess account a token belongs to.
type Identity struct {
	ID       string
	Username string
}

// Signer issues stateless HMAC-SHA256 tokens: base64url(payload).base64url(sig).
// No session table or shared state is needed, so any number of replicas can
// verify a token on CPU alone. Signing out or rotating SESSION_SECRET invalidates
// tokens; tokens otherwise live for their ttl.
type Signer struct {
	secret []byte
	now    func() time.Time
}

func NewSigner(secret []byte) *Signer {
	return &Signer{secret: secret, now: time.Now}
}

type claims struct {
	ID       string `json:"u"`
	Username string `json:"l"`
	Expires  int64  `json:"x"`
}

func (s *Signer) Issue(user Identity, ttl time.Duration) (string, time.Time) {
	expires := s.now().Add(ttl).Truncate(time.Second)
	payload, _ := json.Marshal(claims{ID: user.ID, Username: user.Username, Expires: expires.Unix()})
	body := base64.RawURLEncoding.EncodeToString(payload)

	return body + "." + s.sign(body), expires
}

func (s *Signer) Verify(token string) (Identity, error) {
	body, signature, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(signature), []byte(s.sign(body))) {
		return Identity{}, ErrInvalidToken
	}

	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return Identity{}, ErrInvalidToken
	}

	var c claims
	if err := json.Unmarshal(payload, &c); err != nil || c.ID == "" || s.now().Unix() >= c.Expires {
		return Identity{}, ErrInvalidToken
	}

	return Identity{ID: c.ID, Username: c.Username}, nil
}

func (s *Signer) sign(body string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

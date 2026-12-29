package auth

import (
	"strings"
	"testing"
	"time"
)

func TestSessionRoundTrip(t *testing.T) {
	signer := NewSigner([]byte(strings.Repeat("s", 32)))
	user := Identity{ID: "someuser", Username: "SomeUser"}

	token, expires := signer.Issue(user, time.Hour)
	got, err := signer.Verify(token)
	if err != nil || got != user {
		t.Fatalf("Verify = %+v, %v; want %+v", got, err, user)
	}
	if time.Until(expires) > time.Hour || time.Until(expires) < 59*time.Minute {
		t.Errorf("unexpected expiry %v", expires)
	}
}

func TestSessionRejectsBadTokens(t *testing.T) {
	secret := []byte(strings.Repeat("s", 32))
	signer := NewSigner(secret)
	token, _ := signer.Issue(Identity{ID: "someuser", Username: "SomeUser"}, time.Hour)
	body, _, _ := strings.Cut(token, ".")

	past := NewSigner(secret)
	past.now = func() time.Time { return time.Now().Add(-2 * time.Hour) }
	expired, _ := past.Issue(Identity{ID: "someuser", Username: "SomeUser"}, time.Hour)

	other, _ := NewSigner([]byte(strings.Repeat("t", 32))).Issue(Identity{ID: "someuser", Username: "SomeUser"}, time.Hour)

	for name, bad := range map[string]string{
		"empty":         "",
		"no signature":  body,
		"tampered body": "x" + token,
		"tampered sig":  token + "x",
		"other secret":  other,
		"expired":       expired,
		"bad base64":    "!!!.!!!",
	} {
		if _, err := signer.Verify(bad); err != ErrInvalidToken {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestTokenCipher(t *testing.T) {
	cipher, err := NewTokenCipher([]byte(strings.Repeat("s", 32)))
	if err != nil {
		t.Fatal(err)
	}

	a, err := cipher.Encrypt("lip_secret_token")
	if err != nil {
		t.Fatal(err)
	}
	b, err := cipher.Encrypt("lip_secret_token")
	if err != nil {
		t.Fatal(err)
	}
	if string(a) == string(b) {
		t.Error("two encryptions produced identical ciphertexts; nonce must be random")
	}

	plain, err := cipher.Decrypt(a)
	if err != nil || plain != "lip_secret_token" {
		t.Fatalf("Decrypt = %q, %v", plain, err)
	}

	other, _ := NewTokenCipher([]byte(strings.Repeat("z", 32)))
	if _, err := other.Decrypt(a); err != ErrCiphertext {
		t.Errorf("other key err = %v, want ErrCiphertext", err)
	}
	if _, err := cipher.Decrypt(a[:4]); err != ErrCiphertext {
		t.Errorf("short ciphertext err = %v, want ErrCiphertext", err)
	}
}

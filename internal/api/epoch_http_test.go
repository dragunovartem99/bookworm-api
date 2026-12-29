package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dragunovartem99/bookworm-api/internal/auth"
	"github.com/dragunovartem99/bookworm-api/internal/lichess"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

func TestSyncSurvivesDatabaseRecreationWithExistingStatelessSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bookworm.db")
	secret := []byte(strings.Repeat("s", 32))
	signer := auth.NewSigner(secret)
	cipher, err := auth.NewTokenCipher(secret)
	if err != nil {
		t.Fatal(err)
	}
	handlerFor := func(st *store.Store) http.Handler {
		return NewServer(Options{
			Store: st,
			Lichess: fakeLichess{users: map[string]lichess.User{
				"alice-token": {ID: "alice", Username: "Alice"},
			}},
			Signer: signer, Cipher: cipher, AllowedOrigins: []string{"https://ui.example"},
		})
	}

	first, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h1 := &harness{handler: handlerFor(first)}
	session := signIn(t, h1, "alice-token")
	initial := decodeBody[syncResponse](t, h1.do(http.MethodPost, "/sync", session, map[string]any{
		"since": 0, "progress": []map[string]any{{"cardKey": "s:c:white:e2e4", "dueAt": 10, "interval": 1, "reviews": 1, "reviewedAt": 100}},
	}))
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}

	fresh, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	h2 := &harness{handler: handlerFor(fresh)}

	// The pre-reset stateless token still verifies by HMAC. Sync must recreate
	// the missing users row and hand back the new epoch instead of returning 500.
	pull := h2.do(http.MethodPost, "/sync", session, map[string]any{"since": initial.Seq})
	if pull.Code != http.StatusOK {
		t.Fatalf("sync after DB recreation = %d %s", pull.Code, pull.Body.String())
	}
	after := decodeBody[syncResponse](t, pull)
	if after.Epoch == "" || after.Epoch == initial.Epoch {
		t.Fatalf("expected a new database epoch, got %q (was %q)", after.Epoch, initial.Epoch)
	}

	// EnsureUser must not touch an already stored token_enc on later syncs.
	pushed := h2.do(http.MethodPost, "/sync", session, map[string]any{
		"resets": []map[string]any{{"prefix": "s:", "resetAt": 1000}},
	})
	if pushed.Code != http.StatusOK {
		t.Fatalf("push after DB recreation = %d %s", pushed.Code, pushed.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(pushed.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	var snap syncResponse
	if err := json.Unmarshal(pushed.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Resets) != 1 || snap.Resets[0].ResetAt != 1000 || raw["resets"] == nil {
		t.Fatalf("resets missing from response: %s", pushed.Body.String())
	}
}

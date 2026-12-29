package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dragunovartem99/bookworm-api/internal/auth"
	"github.com/dragunovartem99/bookworm-api/internal/lichess"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

type fakeLichess struct {
	users map[string]lichess.User
	errs  map[string]error
}

func (f fakeLichess) Verify(_ context.Context, token string) (lichess.User, error) {
	if err, ok := f.errs[token]; ok {
		return lichess.User{}, err
	}
	if user, ok := f.users[token]; ok {
		return user, nil
	}
	return lichess.User{}, lichess.ErrInvalidToken
}

type harness struct {
	handler http.Handler
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	cipher, err := auth.NewTokenCipher([]byte(strings.Repeat("s", 32)))
	if err != nil {
		t.Fatal(err)
	}

	return &harness{handler: NewServer(Options{
		Store: db,
		Lichess: fakeLichess{
			users: map[string]lichess.User{
				"alice-token": {ID: "alice", Username: "Alice"},
				"alice-2":     {ID: "alice", Username: "Alice"},
			},
			errs: map[string]error{
				"boom": errors.New("lichess timeout"),
			},
		},
		Signer:         auth.NewSigner([]byte(strings.Repeat("s", 32))),
		Cipher:         cipher,
		AllowedOrigins: []string{"https://ui.example"},
	})}
}

func (h *harness) do(method, path, bearer string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	switch b := body.(type) {
	case nil:
		reader = bytes.NewReader(nil)
	case string:
		reader = bytes.NewReader([]byte(b))
	default:
		raw, _ := json.Marshal(b)
		reader = bytes.NewReader(raw)
	}

	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return out
}

type signInResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expiresAt"`
	User      struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
}

func signIn(t *testing.T, h *harness, token string) string {
	t.Helper()
	rec := h.do(http.MethodPost, "/auth/lichess", "", map[string]string{"accessToken": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("sign in = %d %s", rec.Code, rec.Body.String())
	}
	return decodeBody[signInResponse](t, rec).Token
}

func TestHealthAndAuth(t *testing.T) {
	h := newHarness(t)

	if rec := h.do(http.MethodGet, "/health", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("health = %d", rec.Code)
	}

	rec := h.do(http.MethodPost, "/auth/lichess", "", map[string]string{"accessToken": "alice-token"})
	if rec.Code != http.StatusOK {
		t.Fatalf("signIn = %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody[signInResponse](t, rec)
	if body.Token == "" || body.User.ID != "alice" || body.User.Username != "Alice" || body.ExpiresAt == 0 {
		t.Fatalf("bad sign-in response: %+v", body)
	}
	session := body.Token

	for _, bad := range []string{"wrong-token"} {
		r := h.do(http.MethodPost, "/auth/lichess", "", map[string]string{"accessToken": bad})
		if r.Code != http.StatusUnauthorized {
			t.Errorf("invalid token signIn = %d, want 401", r.Code)
		}
	}
	if r := h.do(http.MethodPost, "/auth/lichess", "", map[string]string{"accessToken": "boom"}); r.Code != http.StatusBadGateway {
		t.Errorf("upstream failure signIn = %d, want 502", r.Code)
	}

	me := h.do(http.MethodGet, "/me", session, nil)
	if me.Code != http.StatusOK || decodeBody[map[string]string](t, me)["username"] != "Alice" {
		t.Fatalf("/me = %d %s", me.Code, me.Body.String())
	}

	tokRec := h.do(http.MethodGet, "/auth/lichess/token", session, nil)
	if tokRec.Code != http.StatusOK || decodeBody[map[string]string](t, tokRec)["accessToken"] != "alice-token" {
		t.Fatalf("get lichess token = %d %s", tokRec.Code, tokRec.Body.String())
	}

	if r := h.do(http.MethodDelete, "/auth/lichess/token", session, nil); r.Code != http.StatusNoContent {
		t.Fatalf("delete token = %d", r.Code)
	}
	if r := h.do(http.MethodGet, "/auth/lichess/token", session, nil); r.Code != http.StatusNotFound {
		t.Fatalf("token after delete = %d, want 404", r.Code)
	}

	for _, bearer := range []string{"", "garbage", session + "x"} {
		if r := h.do(http.MethodGet, "/me", bearer, nil); r.Code != http.StatusUnauthorized {
			t.Errorf("bearer %q: status = %d, want 401", bearer, r.Code)
		}
	}
}

type syncResponse struct {
	Seq      int64                `json:"seq"`
	Epoch    string               `json:"epoch"`
	Studies  []store.Study        `json:"studies"`
	Progress []store.CardProgress `json:"progress"`
	Resets   []store.ScopeReset   `json:"resets"`
	Stats    *store.UserStats     `json:"stats"`
}

func TestSyncAcrossDevices(t *testing.T) {
	h := newHarness(t)
	deviceA := signIn(t, h, "alice-token")
	deviceB := signIn(t, h, "alice-2")

	pushA := h.do(http.MethodPost, "/sync", deviceA, map[string]any{
		"since":   0,
		"studies": []map[string]any{{"studyId": "abcdefgh", "title": "Sicilian"}},
		"progress": []map[string]any{
			{"cardKey": "c1", "dueAt": 5000, "interval": 2, "reviews": 2, "lapses": 0, "reviewedAt": 1000},
		},
	})
	if pushA.Code != http.StatusOK {
		t.Fatalf("push A = %d %s", pushA.Code, pushA.Body.String())
	}
	snapA := decodeBody[syncResponse](t, pushA)

	// Device B starts empty and pulls the full state.
	pullB := decodeBody[syncResponse](t, h.do(http.MethodPost, "/sync", deviceB, map[string]any{"since": 0}))
	if len(pullB.Studies) != 1 || len(pullB.Progress) != 1 || pullB.Seq != snapA.Seq {
		t.Fatalf("B full pull = %+v", pullB)
	}

	// Device B reviews c1 later (newer reviewedAt) and adds a study, pushing
	// only what it changed since its cursor.
	pushB := h.do(http.MethodPost, "/sync", deviceB, map[string]any{
		"since": pullB.Seq,
		"studies": []map[string]any{
			{"studyId": "12345678", "title": "French"},
		},
		"progress": []map[string]any{
			{"cardKey": "c1", "dueAt": 9000, "interval": 4, "reviews": 3, "lapses": 0, "reviewedAt": 2000},
		},
	})
	if pushB.Code != http.StatusOK {
		t.Fatalf("push B = %d %s", pushB.Code, pushB.Body.String())
	}
	snapB := decodeBody[syncResponse](t, pushB)

	// Device A pulls only its delta and gets B's updates, not its own old rows.
	pullA := decodeBody[syncResponse](t, h.do(http.MethodPost, "/sync", deviceA, map[string]any{"since": snapA.Seq}))
	if len(pullA.Studies) != 1 || pullA.Studies[0].StudyID != "12345678" {
		t.Errorf("A delta studies = %+v", pullA.Studies)
	}
	if len(pullA.Progress) != 1 || pullA.Progress[0].Interval != 4 || pullA.Progress[0].ReviewedAt != 2000 {
		t.Errorf("A delta progress = %+v", pullA.Progress)
	}
	if snapB.Seq != pullA.Seq {
		t.Errorf("cursors disagree: B=%d, A delta=%d", snapB.Seq, pullA.Seq)
	}

	// Removing a study propagates as a tombstone and never leaks to another user.
	if r := h.do(http.MethodPost, "/sync", deviceA, map[string]any{
		"studies": []map[string]any{{"studyId": "12345678", "title": "French", "deleted": true}},
	}); r.Code != http.StatusOK {
		t.Fatalf("tombstone push = %d", r.Code)
	}
	if r := h.do(http.MethodGet, "/sync?since=0", deviceB, nil); r.Code != http.StatusNotFound {
		t.Errorf("legacy GET /sync = %d, want 404", r.Code)
	}
}

func TestValidationCORSAndRateLimit(t *testing.T) {
	h := newHarness(t)
	token := signIn(t, h, "alice-token")

	for name, body := range map[string]any{
		"trailing":         `{"since":0}{"since":0}`,
		"negative since":   map[string]any{"since": -1},
		"bad study id":     map[string]any{"studies": []map[string]any{{"studyId": "bad id!"}}},
		"bad color":        map[string]any{"studies": []map[string]any{{"studyId": "abcdefgh", "color": "purple"}}},
		"bad reset prefix": map[string]any{"resets": []map[string]any{{"prefix": "bad prefix", "resetAt": 1}}},
		"negative reviews": map[string]any{"progress": []map[string]any{{"cardKey": "x", "reviews": -1}}},
	} {
		if r := h.do(http.MethodPost, "/sync", token, body); r.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, r.Code)
		}
	}

	// Additive or legacy unknown fields are ignored instead of failing with 400.
	withUnknown := h.do(http.MethodPost, "/sync", token, map[string]any{
		"since": 0,
		"bogus": 1,
		"studies": []map[string]any{{
			"studyId": "abcdefgh", "title": "Sicilian", "chapterId": "c1", "futureField": true,
		}},
	})
	if withUnknown.Code != http.StatusOK {
		t.Errorf("unknown fields rejected: %d %s", withUnknown.Code, withUnknown.Body.String())
	}

	bigStudies := make([]map[string]any, maxStudiesBatch+1)
	for i := range bigStudies {
		bigStudies[i] = map[string]any{"studyId": "abcdefgh"}
	}
	if r := h.do(http.MethodPost, "/sync", token, map[string]any{"studies": bigStudies}); r.Code != http.StatusBadRequest {
		t.Errorf("oversized study batch = %d, want 400", r.Code)
	}

	// Preflight from the UI passes without auth and with CORS headers; foreign origin gets none.
	pre := httptest.NewRequest(http.MethodOptions, "/sync", nil)
	pre.Header.Set("Origin", "https://ui.example")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, pre)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://ui.example" {
		t.Fatalf("preflight = %d %v", rec.Code, rec.Header())
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Errorf("preflight headers = %q", rec.Header().Get("Access-Control-Allow-Headers"))
	}

	foreign := httptest.NewRequest(http.MethodGet, "/me", nil)
	foreign.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	h.handler.ServeHTTP(rec, foreign)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("foreign origin received CORS allow header")
	}

	// Tombstone fields are accepted and round-trip through the real handler.
	withTombstone := h.do(http.MethodPost, "/sync", token, map[string]any{
		"since": 0,
		"progress": []map[string]any{
			{"cardKey": "s:c:color:k", "dueAt": 0, "interval": 0, "reviews": 0, "lapses": 0, "reviewedAt": 1000, "deleted": true},
		},
	})
	if withTombstone.Code != http.StatusOK {
		t.Fatalf("tombstone sync = %d %s", withTombstone.Code, withTombstone.Body.String())
	}
	if tombSnap := decodeBody[syncResponse](t, withTombstone); len(tombSnap.Progress) != 1 || !tombSnap.Progress[0].Deleted {
		t.Fatalf("tombstone roundtrip = %+v", tombSnap)
	}

	// Sign-in limiter allows signInRequests per window and then returns 429.
	for i := 0; i < signInRequests-1; i++ {
		h.do(http.MethodPost, "/auth/lichess", "", map[string]string{"accessToken": "wrong"})
	}
	rec = h.do(http.MethodPost, "/auth/lichess", "", map[string]string{"accessToken": "wrong"})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("rate limit = %d, want 429 with Retry-After", rec.Code)
	}
}

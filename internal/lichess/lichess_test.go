package lichess

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVerify(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/account" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer good":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"id":"someuser","username":"SomeUser"}`))
		case "Bearer missingname":
			w.Write([]byte(`{"id":"someuser"}`))
		case "Bearer upstream":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	ctx := context.Background()

	user, err := client.Verify(ctx, "good")
	if err != nil || user.ID != "someuser" || user.Username != "SomeUser" {
		t.Fatalf("Verify(good) = %+v, %v", user, err)
	}

	fallback, err := client.Verify(ctx, "missingname")
	if err != nil || fallback.Username != "someuser" {
		t.Errorf("Verify(missingname) username fallback = %+v, %v", fallback, err)
	}

	if _, err := client.Verify(ctx, "bad"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("Verify(bad) err = %v, want ErrInvalidToken", err)
	}

	if _, err := client.Verify(ctx, "upstream"); err == nil || errors.Is(err, ErrInvalidToken) {
		t.Errorf("Verify(upstream) err = %v, want upstream error not ErrInvalidToken", err)
	}
}

func TestVerifyNetworkFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()

	if _, err := NewClient(srv.URL).Verify(context.Background(), "token"); err == nil {
		t.Fatal("expected error for closed server")
	}
}

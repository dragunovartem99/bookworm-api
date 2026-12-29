package api

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPUsesRightmostForwardedFor(t *testing.T) {
	req := httptest.NewRequest("GET", "/health", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	// Client supplied 6.6.6.6; Caddy appended the real peer 1.2.3.4.
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 1.2.3.4")
	if got := clientIP(req); got != "1.2.3.4" {
		t.Fatalf("clientIP = %q, want rightmost 1.2.3.4", got)
	}
}

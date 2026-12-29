package api

import (
	"net/http"
	"testing"

	"github.com/dragunovartem99/bookworm-api/internal/store"
)

type statsSyncResponse struct {
	Seq   int64            `json:"seq"`
	Stats *store.UserStats `json:"stats"`
}

func TestSyncStatsOverHTTP(t *testing.T) {
	h := newHarness(t)
	token := signIn(t, h, "alice-token")

	resp := decodeBody[statsSyncResponse](t, h.do(http.MethodPost, "/sync", token, map[string]any{
		"since": 0,
		"stats": map[string]any{
			"totalPoints": 40, "streakDays": 2, "lastDay": "2026-12-29", "updatedAt": 5000,
		},
	}))
	if resp.Stats == nil || resp.Stats.TotalPoints != 40 || resp.Stats.StreakDays != 2 {
		t.Fatalf("stats push response = %+v", resp.Stats)
	}

	bad := h.do(http.MethodPost, "/sync", token, map[string]any{
		"stats": map[string]any{"totalPoints": -1, "streakDays": 0, "lastDay": "", "updatedAt": 1},
	})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("negative points status = %d, want 400", bad.Code)
	}

	badDay := h.do(http.MethodPost, "/sync", token, map[string]any{
		"stats": map[string]any{"totalPoints": 10, "streakDays": 1, "lastDay": "29.12.26", "updatedAt": 6000},
	})
	if badDay.Code != http.StatusBadRequest {
		t.Fatalf("bad day status = %d, want 400", badDay.Code)
	}
}

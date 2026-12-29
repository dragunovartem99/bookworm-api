package api

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
)

// Verifies the shared FE/BE golden request against DisallowUnknownFields and
// checks that stats and card tombstones round-trip over real HTTP handlers.
func TestSyncGoldenContract(t *testing.T) {
	raw, err := os.ReadFile("testdata/sync-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Request json.RawMessage `json:"request"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t)
	session := signIn(t, h, "alice-token")
	rec := h.do(http.MethodPost, "/sync", session, string(fixture.Request))
	if rec.Code != http.StatusOK {
		t.Fatalf("golden SyncPush rejected: %d %s", rec.Code, rec.Body.String())
	}

	var snap struct {
		Seq     int64  `json:"seq"`
		Epoch   string `json:"epoch"`
		Studies []struct {
			UpdatedAt *int64 `json:"updatedAt"`
		} `json:"studies"`
		Progress []struct {
			Deleted bool `json:"deleted"`
		} `json:"progress"`
		Stats *struct {
			TotalPoints int64 `json:"totalPoints"`
		} `json:"stats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Stats == nil || snap.Stats.TotalPoints != 10 || len(snap.Progress) != 2 {
		t.Fatalf("unexpected sync snapshot: %s", rec.Body.String())
	}
	foundDeleted := false
	for _, card := range snap.Progress {
		if card.Deleted {
			foundDeleted = true
		}
	}
	if snap.Epoch == "" {
		t.Fatalf("missing database epoch in response: %s", rec.Body.String())
	}
	if !foundDeleted || len(snap.Studies) != 1 || snap.Studies[0].UpdatedAt == nil {
		t.Fatalf("missing tombstone or updatedAt in response: %s", rec.Body.String())
	}
}

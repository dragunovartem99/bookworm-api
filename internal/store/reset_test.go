package store

import (
	"context"
	"testing"
)

func TestScopeResetsBeatOfflineOlderCardsAndKeepNewerReviews(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	seed, err := s.Sync(ctx, "alice", SyncInput{
		Progress: []CardProgress{{CardKey: "s:c1:white:e2e4", DueAt: 50, ReviewedAt: 100}},
	})
	if err != nil {
		t.Fatal(err)
	}

	resetSnap, err := s.Sync(ctx, "alice", SyncInput{
		Since:  seed.Seq,
		Resets: []ScopeReset{{Prefix: "s:c1:", ResetAt: 200}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resetSnap.Progress) != 1 || !resetSnap.Progress[0].Deleted || resetSnap.Progress[0].ReviewedAt != 200 {
		t.Fatalf("existing card not tombstoned by scope reset: %+v", resetSnap.Progress)
	}

	// Offline device pushes two reviews created before reset: one key never seen by
	// the server and one already tombstoned. Both must stay deleted. A review after
	// reset must remain active.
	res, err := s.Sync(ctx, "alice", SyncInput{
		Since: resetSnap.Seq,
		Progress: []CardProgress{
			{CardKey: "s:c1:white:e7e5", DueAt: 180, ReviewedAt: 180},
			{CardKey: "s:c1:white:e2e4", DueAt: 150, ReviewedAt: 150},
			{CardKey: "s:c1:white:g1f3", DueAt: 500, ReviewedAt: 300},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]CardProgress{}
	for _, card := range res.Progress {
		byKey[card.CardKey] = card
	}
	if c := byKey["s:c1:white:e7e5"]; !c.Deleted || c.ReviewedAt != 200 {
		t.Fatalf("unsynced pre-reset card revived: %+v", c)
	}
	if c := byKey["s:c1:white:e2e4"]; !c.Deleted {
		t.Fatalf("older write revived tombstone: %+v", c)
	}
	if c := byKey["s:c1:white:g1f3"]; c.Deleted || c.ReviewedAt != 300 {
		t.Fatalf("post-reset review rejected: %+v", c)
	}

	// Stale scope reset loses and receives the winning watermark back.
	stale, err := s.Sync(ctx, "alice", SyncInput{
		Resets: []ScopeReset{{Prefix: "s:c1:", ResetAt: 120}},
	})
	if err != nil || len(stale.Resets) != 1 || stale.Resets[0].ResetAt != 200 {
		t.Fatalf("winning reset not echoed: %+v err=%v", stale.Resets, err)
	}
}

func TestEnsureUserOnSyncPreservesExistingToken(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "encrypted-token")

	if _, err := s.Sync(ctx, "alice", SyncInput{
		Stats: &UserStats{TotalPoints: 10, StreakDays: 1, LastDay: "2026-12-29", UpdatedAt: 100},
	}); err != nil {
		t.Fatal(err)
	}
	token, err := s.Token(ctx, "alice")
	if err != nil || string(token) != "encrypted-token" {
		t.Fatalf("token_enc was modified by Sync: %q err=%v", token, err)
	}
}

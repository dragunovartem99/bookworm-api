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

	// Watermark only: no mass card tombstones, no seq bump, pre-reset card hidden.
	resetSnap, err := s.Sync(ctx, "alice", SyncInput{
		Since:  seed.Seq,
		Resets: []ScopeReset{{Prefix: "s:c1:", ResetAt: 200}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resetSnap.Progress) != 0 || resetSnap.Seq != seed.Seq || len(resetSnap.Resets) != 1 {
		t.Fatalf("unexpected reset snapshot: %+v", resetSnap)
	}

	// Offline device pushes two reviews created before reset (one never seen by
	// the server, one already on server) and one review after reset.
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
	if len(res.Progress) != 1 || res.Progress[0].CardKey != "s:c1:white:g1f3" || res.Progress[0].Deleted {
		t.Fatalf("expected only post-reset review active, got %+v", res.Progress)
	}

	// Fresh full pull must not see pre-reset rows at all.
	full, err := s.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil || len(full.Progress) != 1 || full.Progress[0].CardKey != "s:c1:white:g1f3" {
		t.Fatalf("full pull after reset = %+v err=%v", full, err)
	}

	// Stale scope reset loses and receives the winning watermark back.
	stale, err := s.Sync(ctx, "alice", SyncInput{
		Resets: []ScopeReset{{Prefix: "s:c1:", ResetAt: 120}},
	})
	if err != nil || len(stale.Resets) != 1 || stale.Resets[0].ResetAt != 200 {
		t.Fatalf("winning reset not echoed: %+v err=%v", stale.Resets, err)
	}
}

func TestStudyDeletionWatermarkRejectsNeverSeenOfflineCards(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	if _, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Sicilian", UpdatedAt: 1000}},
	}); err != nil {
		t.Fatal(err)
	}
	del, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Deleted: true, UpdatedAt: 2000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range del.Resets {
		if r.Prefix == "abcdefgh:" && r.ResetAt == 2000 {
			found = true
		}
	}
	if !found {
		t.Fatalf("study deletion did not write scope watermark: %+v", del.Resets)
	}

	// Offline branch card the server never saw before cannot revive after re-import.
	if _, err := s.Sync(ctx, "alice", SyncInput{
		Studies:  []Study{{StudyID: "abcdefgh", Title: "Sicilian", Deleted: false, UpdatedAt: 3000}},
		Progress: []CardProgress{{CardKey: "abcdefgh:c9:white:a2a4", DueAt: 4000, ReviewedAt: 1500}},
	}); err != nil {
		t.Fatal(err)
	}
	full, err := s.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil || len(full.Progress) != 0 {
		t.Fatalf("pre-deletion offline card revived: %+v err=%v", full, err)
	}
}

func TestEnsureUserOnSyncPreservesExistingToken(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "encrypted-token")

	if _, err := s.Sync(ctx, "alice", SyncInput{
		Username: "Alice",
		Stats:    &UserStats{TotalPoints: 10, StreakDays: 1, LastDay: "2026-12-29", UpdatedAt: 100},
	}); err != nil {
		t.Fatal(err)
	}
	token, err := s.Token(ctx, "alice")
	if err != nil || string(token) != "encrypted-token" {
		t.Fatalf("token_enc was modified by Sync: %q err=%v", token, err)
	}
}

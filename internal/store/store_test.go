package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "bookworm.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func createUser(t *testing.T, s *Store, id, token string) {
	t.Helper()
	if err := s.UpsertUser(context.Background(), User{LichessID: id, Username: id, TokenEnc: []byte(token)}); err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
}

func TestTokenStorage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "enc-v1")

	token, err := s.Token(ctx, "alice")
	if err != nil || !bytes.Equal(token, []byte("enc-v1")) {
		t.Fatalf("Token = %q, %v", token, err)
	}

	if _, err := s.Token(ctx, "bob"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user err = %v, want ErrNotFound", err)
	}

	if err := s.DeleteToken(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Token(ctx, "alice"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete err = %v, want ErrNotFound", err)
	}
}

func TestSyncDeltaAndLastWriteWins(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")
	createUser(t, s, "bob", "tok")

	first, err := s.Sync(ctx, "alice", SyncInput{
		Since:   0,
		Studies: []Study{{StudyID: "abcdefgh", Title: "Sicilian"}},
		Progress: []CardProgress{
			{CardKey: "c1", DueAt: 1000, Interval: 1, Reviews: 1, ReviewedAt: 200},
			{CardKey: "c2", DueAt: 2000, Interval: 2, Reviews: 2, ReviewedAt: 200},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 1 || len(first.Studies) != 1 || len(first.Progress) != 2 {
		t.Fatalf("unexpected first snapshot: %+v", first)
	}

	// A stale write on c1 (reviewedAt 150 < 200) is ignored while a fresh write
	// on c2 (reviewedAt 300) wins.
	updated, err := s.Sync(ctx, "alice", SyncInput{
		Since: first.Seq,
		Progress: []CardProgress{
			{CardKey: "c1", DueAt: 999, Interval: 9, Reviews: 99, ReviewedAt: 150},
			{CardKey: "c2", DueAt: 3000, Interval: 3, Reviews: 3, ReviewedAt: 300},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Studies) != 1 {
		t.Fatalf("conflict should return a full snapshot, got studies: %+v", updated.Studies)
	}
	byKeyUpdated := map[string]CardProgress{}
	for _, card := range updated.Progress {
		byKeyUpdated[card.CardKey] = card
	}
	if byKeyUpdated["c2"].Interval != 3 || byKeyUpdated["c1"].Interval != 1 || byKeyUpdated["c1"].ReviewedAt != 200 {
		t.Fatalf("expected winning c1 echo and updated c2 in response, got %+v", updated.Progress)
	}

	full, err := s.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]CardProgress{}
	for _, card := range full.Progress {
		byKey[card.CardKey] = card
	}
	if byKey["c1"].Interval != 1 || byKey["c2"].Interval != 3 {
		t.Fatalf("last-write-wins wrong: %+v", byKey)
	}

	// Bob sees none of Alice's cards and his own sequence starts at 1.
	bob, err := s.Sync(ctx, "bob", SyncInput{Since: 0, Studies: []Study{{
		StudyID: "12345678", Title: "Ruy",
	}}})
	if err != nil || bob.Seq != 1 || len(bob.Progress) != 0 || len(bob.Studies) != 1 {
		t.Fatalf("user isolation failed: %+v, %v", bob, err)
	}

	// Tombstones travel in deltas so other devices know to remove a study.
	del, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Deleted: true}},
	})
	if err != nil || len(del.Studies) != 1 || !del.Studies[0].Deleted {
		t.Fatalf("tombstone delta = %+v, %v", del, err)
	}

	onlyNew, err := s.Sync(ctx, "alice", SyncInput{Since: full.Seq})
	if err != nil || len(onlyNew.Studies) != 1 || onlyNew.Studies[0].StudyID != "abcdefgh" {
		t.Fatalf("delta since full.Seq = %+v, %v", onlyNew, err)
	}
}

func TestStudyDeletionWatermarkRejectsStaleCards(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	_, err := s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Title: "Sicilian", UpdatedAt: 1000}},
		Progress: []CardProgress{
			{CardKey: "abcdefgh:c1:white:e2e4", DueAt: 5000, ReviewedAt: 2000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// The study deletion watermark rejects stale reviews without rewriting
	// every existing card row.
	_, err = s.Sync(ctx, "alice", SyncInput{
		Studies: []Study{{StudyID: "abcdefgh", Deleted: true, UpdatedAt: 5000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var reviewedAt int64
	var deleted bool
	if err := s.db.QueryRow(`SELECT reviewed_at, deleted FROM card_progress WHERE lichess_id = ? AND card_key = ?`,
		"alice", "abcdefgh:c1:white:e2e4").Scan(&reviewedAt, &deleted); err != nil {
		t.Fatal(err)
	}
	if reviewedAt != 2000 || deleted {
		t.Fatalf("deletion should not rewrite card rows: reviewedAt=%d deleted=%v", reviewedAt, deleted)
	}
	_, err = s.Sync(ctx, "alice", SyncInput{
		Progress: []CardProgress{
			{CardKey: "abcdefgh:c1:white:e2e4", DueAt: 9000, ReviewedAt: 3000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	full, err := s.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil {
		t.Fatal(err)
	}
	// Pre-reset tombstones and rows are filtered by the study's reset watermark.
	if len(full.Progress) != 0 {
		t.Fatalf("stale card write revived deleted study progress: %+v", full.Progress)
	}
}

func TestConcurrentSync(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	createUser(t, s, "alice", "tok")

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.Sync(ctx, "alice", SyncInput{
				Progress: []CardProgress{{
					CardKey: "card-" + string(rune('a'+i)), DueAt: 1, ReviewedAt: int64(i + 1),
				}},
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent sync failed: %v", err)
		}
	}

	snap, err := s.Sync(ctx, "alice", SyncInput{Since: 0})
	if err != nil || len(snap.Progress) != 20 || snap.Seq != 20 {
		t.Fatalf("final snapshot len=%d seq=%d err=%v", len(snap.Progress), snap.Seq, err)
	}
}

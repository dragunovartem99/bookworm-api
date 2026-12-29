package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
)

// ensureEpoch returns the database generation ID, creating it once per SQLite
// file. Deleting and recreating the database file produces a new epoch, which
// tells clients to re-seed the fresh server database from their local state.
func ensureEpoch(db *sql.DB) (string, error) {
	candidate := make([]byte, 16)
	if _, err := rand.Read(candidate); err != nil {
		return "", fmt.Errorf("generate epoch: %w", err)
	}
	if _, err := db.Exec(
		`INSERT INTO app_meta (key, value) VALUES ('epoch', ?) ON CONFLICT (key) DO NOTHING`,
		hex.EncodeToString(candidate),
	); err != nil {
		return "", fmt.Errorf("insert epoch: %w", err)
	}

	var epoch string
	if err := db.QueryRow(`SELECT value FROM app_meta WHERE key = 'epoch'`).Scan(&epoch); err != nil {
		return "", fmt.Errorf("read epoch: %w", err)
	}
	return epoch, nil
}

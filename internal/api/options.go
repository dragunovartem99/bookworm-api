package api

import (
	"context"
	"log/slog"

	"github.com/dragunovartem99/bookworm-api/internal/auth"
	"github.com/dragunovartem99/bookworm-api/internal/lichess"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

// Lichess verifies an OAuth access token and returns its owner. Declared as an
// interface here so handlers can be tested without network access.
type Lichess interface {
	Verify(ctx context.Context, accessToken string) (lichess.User, error)
}

type Options struct {
	Store          *store.Store
	Lichess        Lichess
	Signer         *auth.Signer
	Cipher         *auth.TokenCipher
	AllowedOrigins []string
	Logger         *slog.Logger
}

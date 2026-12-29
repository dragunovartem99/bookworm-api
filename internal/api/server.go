// Package api serves the bookworm-api HTTP JSON API.
package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/dragunovartem99/bookworm-api/internal/auth"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

const (
	// signInRequests ration the only unauthenticated route that calls Lichess.
	signInRequests = 10
	signInWindow   = 10 * time.Minute

	// readRequests caps total traffic per client IP.
	readRequests = 300
	readWindow   = time.Minute

	// syncRequests cap one account's write batches per minute.
	syncRequests = 120
	syncWindow   = time.Minute

	// sessionTTL keeps a Lichess sign-in valid for three months without a
	// server-side session table.
	sessionTTL = 90 * 24 * time.Hour

	maxBodyBytes     = 4 << 20
	maxSignInBytes   = 4 << 10
	maxProgressBatch = 20_000
	maxStudiesBatch  = 1_000
)

type server struct {
	store          *store.Store
	lichess        Lichess
	signer         *auth.Signer
	cipher         *auth.TokenCipher
	allowedOrigins []string
	log            *slog.Logger
}

func NewServer(opts Options) http.Handler {
	s := &server{
		store:          opts.Store,
		lichess:        opts.Lichess,
		signer:         opts.Signer,
		cipher:         opts.Cipher,
		allowedOrigins: opts.AllowedOrigins,
		log:            opts.Logger,
	}
	if s.log == nil {
		s.log = slog.Default()
	}

	signIn := newLimiter(signInRequests, signInWindow).limit(clientIP)
	syncLimit := newLimiter(syncRequests, syncWindow).limit(userKey)
	authed := s.requireAuth

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.Handle("POST /auth/lichess", signIn(http.HandlerFunc(s.signInLichess)))

	mux.Handle("GET /me", authed(http.HandlerFunc(s.me)))
	mux.Handle("GET /auth/lichess/token", authed(http.HandlerFunc(s.getLichessToken)))
	mux.Handle("DELETE /auth/lichess/token", authed(http.HandlerFunc(s.deleteLichessToken)))
	mux.Handle("GET /sync", authed(http.HandlerFunc(s.getSync)))
	mux.Handle("POST /sync", authed(syncLimit(http.HandlerFunc(s.postSync))))
	mux.HandleFunc("/", s.notFound)

	return chain(mux,
		recoverPanics(s.log),
		logRequests(s.log),
		cors(opts.AllowedOrigins),
		newLimiter(readRequests, readWindow).limit(clientIP),
	)
}

type middleware func(http.Handler) http.Handler

func chain(h http.Handler, wrappers ...middleware) http.Handler {
	for i := len(wrappers) - 1; i >= 0; i-- {
		h = wrappers[i](h)
	}
	return h
}

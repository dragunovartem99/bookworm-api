// Command bookworm-api serves the sync backend for Bookworm: Lichess OAuth
// token exchange and compact opening-study progress sync.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dragunovartem99/bookworm-api/internal/api"
	"github.com/dragunovartem99/bookworm-api/internal/auth"
	"github.com/dragunovartem99/bookworm-api/internal/config"
	"github.com/dragunovartem99/bookworm-api/internal/lichess"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

const shutdownGrace = 15 * time.Second

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	if err := run(log); err != nil {
		log.Error("server stopped", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	cipher, err := auth.NewTokenCipher(cfg.SessionSecret)
	if err != nil {
		return err
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	handler := api.NewServer(api.Options{
		Store:          db,
		Lichess:        lichess.NewClient(cfg.LichessURL),
		Signer:         auth.NewSigner(cfg.SessionSecret),
		Cipher:         cipher,
		AllowedOrigins: cfg.AllowedOrigins,
		Logger:         log,
	})

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	listening := make(chan error, 1)
	go func() {
		log.Info("listening", slog.String("addr", cfg.Addr))
		listening <- server.ListenAndServe()
	}()

	select {
	case err := <-listening:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		stop()
		log.Info("shutting down", slog.Duration("grace", shutdownGrace))
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/dragunovartem99/bookworm-api/internal/lichess"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

// apiError is a failure whose status and message are safe to return to clients.
type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

func badRequest(message string) error { return &apiError{http.StatusBadRequest, message} }

var (
	errUnauthorized = &apiError{http.StatusUnauthorized, "Sign in required"}
	errNotFound     = &apiError{http.StatusNotFound, "Not found"}
	errNoLichessTok = &apiError{http.StatusNotFound, "No Lichess token stored"}
	errTooLarge     = &apiError{http.StatusRequestEntityTooLarge, "Request body is too large"}
	errLichessDown  = &apiError{http.StatusBadGateway, "Could not verify token with Lichess right now"}
)

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var known *apiError
	switch {
	case errors.As(err, &known):
	case errors.Is(err, lichess.ErrInvalidToken):
		known = &apiError{http.StatusUnauthorized, "Invalid Lichess token"}
	case errors.Is(err, store.ErrNotFound):
		known = errNotFound
	default:
		s.log.ErrorContext(r.Context(), "request failed",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Any("error", err),
		)
		known = &apiError{http.StatusInternalServerError, "Internal server error"}
	}

	writeError(w, known.status, known.message)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, `{"error":"Internal server error"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(body)
}

func (s *server) notFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "Not found")
}

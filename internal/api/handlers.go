package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/dragunovartem99/bookworm-api/internal/auth"
	"github.com/dragunovartem99/bookworm-api/internal/lichess"
	"github.com/dragunovartem99/bookworm-api/internal/store"
)

const maxLichessTokenLength = 1024

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) signInLichess(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccessToken string `json:"accessToken"`
	}
	if err := decodeJSON(w, r, maxSignInBytes, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	accessToken := strings.TrimSpace(body.AccessToken)
	if accessToken == "" || len(accessToken) > maxLichessTokenLength {
		s.fail(w, r, badRequest("accessToken must be a non-empty Lichess OAuth token"))
		return
	}

	user, err := s.lichess.Verify(r.Context(), accessToken)
	if err != nil {
		if errors.Is(err, lichess.ErrInvalidToken) {
			s.fail(w, r, err)
			return
		}
		s.log.WarnContext(r.Context(), "lichess token verification failed")
		s.fail(w, r, errLichessDown)
		return
	}

	encrypted, err := s.cipher.Encrypt(accessToken)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.store.UpsertUser(r.Context(), store.User{
		LichessID: user.ID,
		Username:  user.Username,
		TokenEnc:  encrypted,
	}); err != nil {
		s.fail(w, r, err)
		return
	}

	identity := auth.Identity{ID: user.ID, Username: user.Username}
	token, expires := s.signer.Issue(identity, sessionTTL)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     token,
		"expiresAt": expires.Unix(),
		"user":      map[string]string{"id": user.ID, "username": user.Username},
	})
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	user := identity(r)
	writeJSON(w, http.StatusOK, map[string]string{"id": user.ID, "username": user.Username})
}

func (s *server) getLichessToken(w http.ResponseWriter, r *http.Request) {
	data, err := s.store.Token(r.Context(), identity(r).ID)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, errNoLichessTok)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}

	plain, err := s.cipher.Decrypt(data)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"accessToken": plain})
}

func (s *server) deleteLichessToken(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteToken(r.Context(), identity(r).ID); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

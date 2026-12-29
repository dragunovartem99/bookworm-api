package api

import (
	"net/http"
	"strconv"

	"github.com/dragunovartem99/bookworm-api/internal/store"
)

type syncRequest struct {
	Since    int64                `json:"since"`
	Studies  []store.Study        `json:"studies"`
	Progress []store.CardProgress `json:"progress"`
}

func (s *server) getSync(w http.ResponseWriter, r *http.Request) {
	since := int64(0)
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			s.fail(w, r, badRequest("since must be a non-negative integer"))
			return
		}
		since = parsed
	}

	snapshot, err := s.store.Changes(r.Context(), identity(r).ID, since)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, snapshot)
}

func (s *server) postSync(w http.ResponseWriter, r *http.Request) {
	var body syncRequest
	if err := decodeJSON(w, r, maxBodyBytes, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := validateSync(&body); err != nil {
		s.fail(w, r, err)
		return
	}

	snapshot, err := s.store.Sync(r.Context(), identity(r).ID, store.SyncInput{
		Since:    body.Since,
		Studies:  body.Studies,
		Progress: body.Progress,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, snapshot)
}

func validateSync(body *syncRequest) error {
	if body.Since < 0 {
		return badRequest("since must be a non-negative integer")
	}
	if len(body.Studies) > maxStudiesBatch {
		return badRequest("at most 1000 studies per sync request")
	}
	if len(body.Progress) > maxProgressBatch {
		return badRequest("at most 20000 progress cards per sync request")
	}

	for i := range body.Studies {
		study := &body.Studies[i]
		if !validStudyID(study.StudyID) {
			return badRequest("studyId must be 1-32 ASCII letters or digits")
		}
		if len(study.Title) > 512 {
			return badRequest("study title must be at most 512 bytes")
		}
		if study.Color == "" {
			study.Color = "white"
		}
		if study.Color != "white" && study.Color != "black" {
			return badRequest("study color must be white or black")
		}
	}

	for _, card := range body.Progress {
		if len(card.CardKey) == 0 || len(card.CardKey) > 512 {
			return badRequest("cardKey must be 1-512 bytes")
		}
		if card.DueAt < 0 || card.Interval < 0 || card.Reviews < 0 || card.Lapses < 0 || card.ReviewedAt < 0 {
			return badRequest("card progress fields must be non-negative integers")
		}
	}

	return nil
}

func validStudyID(id string) bool {
	if len(id) == 0 || len(id) > 32 {
		return false
	}
	for _, ch := range id {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return false
		}
	}

	return true
}

package api

import (
	"net/http"
	"strings"

	"github.com/dragunovartem99/bookworm-api/internal/store"
)

type syncRequest struct {
	Since    int64                `json:"since"`
	Studies  []store.Study        `json:"studies"`
	Progress []store.CardProgress `json:"progress"`
	Resets   []store.ScopeReset   `json:"resets"`
	Stats    *store.UserStats     `json:"stats,omitempty"`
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
		Username: identity(r).Username,
		Studies:  body.Studies,
		Progress: body.Progress,
		Resets:   body.Resets,
		Stats:    body.Stats,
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
	if len(body.Resets) > maxResetBatch {
		return badRequest("at most 1000 scope resets per sync request")
	}

	for i := range body.Studies {
		study := &body.Studies[i]
		if !validStudyID(study.StudyID) {
			return badRequest("studyId must be 1-32 ASCII letters or digits")
		}
		if len(study.Title) > 512 {
			return badRequest("study title must be at most 512 bytes")
		}
		if study.UpdatedAt < 0 || study.UpdatedAt > maxEpochMillis {
			return badRequest("study updatedAt must be a non-negative epoch millisecond")
		}
		if study.Color == "" {
			study.Color = "white"
		}
		if study.Color != "white" && study.Color != "black" {
			return badRequest("study color must be white or black")
		}
	}

	for _, reset := range body.Resets {
		if !validResetPrefix(reset.Prefix) || reset.ResetAt < 0 || reset.ResetAt > maxEpochMillis {
			return badRequest("reset prefix must be studyId: or studyId:chapterId: and resetAt a non-negative timestamp")
		}
	}

	for _, card := range body.Progress {
		if len(card.CardKey) == 0 || len(card.CardKey) > 2048 {
			return badRequest("cardKey must be 1-2048 bytes")
		}
		if card.DueAt < 0 || card.DueAt > maxEpochMillis || card.Interval < 0 || card.Reviews < 0 ||
			card.Lapses < 0 || card.ReviewedAt < 0 || card.ReviewedAt > maxEpochMillis {
			return badRequest("card progress fields must be non-negative timestamps and integers")
		}
	}

	if body.Stats != nil {
		return validateStats(body.Stats)
	}

	return nil
}

const maxEpochMillis = int64(9_007_199_254_740_991) // Number.MAX_SAFE_INTEGER

func validateStats(stats *store.UserStats) error {
	if stats.TotalPoints < 0 || stats.StreakDays < 0 || stats.UpdatedAt < 0 || stats.UpdatedAt > maxEpochMillis {
		return badRequest("stats fields must be non-negative integers")
	}
	if !validDayKey(stats.LastDay) {
		return badRequest("stats lastDay must be YYYY-MM-DD or empty")
	}
	return nil
}

func validDayKey(day string) bool {
	if day == "" {
		return true
	}
	if len(day) != 10 || day[4] != '-' || day[7] != '-' {
		return false
	}
	for i := 0; i < len(day); i++ {
		if i == 4 || i == 7 {
			continue
		}
		if day[i] < '0' || day[i] > '9' {
			return false
		}
	}
	return true
}

func validResetPrefix(prefix string) bool {
	if !strings.HasSuffix(prefix, ":") || len(prefix) > 130 {
		return false
	}
	parts := strings.Split(prefix[:len(prefix)-1], ":")
	if len(parts) < 1 || len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		if !validPrefixPart(part) {
			return false
		}
	}
	return true
}

func validPrefixPart(part string) bool {
	if part == "" {
		return false
	}
	for _, ch := range part {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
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

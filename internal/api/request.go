package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// decodeJSON reads a size-capped JSON body and rejects unknown fields or
// trailing data so typos in clients fail loudly instead of being ignored.
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, into any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()

	if err := dec.Decode(into); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return errTooLarge
		}
		return badRequest("body must be valid JSON matching the documented shape")
	}
	if err := dec.Decode(new(struct{})); !errors.Is(err, io.EOF) {
		return badRequest("body must contain a single JSON object")
	}

	return nil
}

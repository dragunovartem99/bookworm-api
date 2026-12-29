package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// decodeJSON reads a size-capped JSON body and ignores unknown fields (so
// additive protocol fields never break older clients) while rejecting
// trailing data.
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, into any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))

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

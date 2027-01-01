package handlers

import (
	"errors"
	"io"
	"net/http"
)

// readBoundedBody reads the request body up to maxBytes. On failure it
// returns the HTTP status the handler should write: 413 when the body
// exceeds maxBytes, 400 for any other read error.
func readBoundedBody(w http.ResponseWriter, req *http.Request, maxBytes int64) ([]byte, int, error) {
	bd, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return nil, http.StatusRequestEntityTooLarge, err
		}
		return nil, http.StatusBadRequest, err
	}
	return bd, http.StatusOK, nil
}

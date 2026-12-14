// Package response provides convenience functions to write into a http.ResponseWriter.
package response

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	httperror "github.com/portainer/portainer/pkg/libhttp/error"
	"github.com/rs/zerolog/log"

	"github.com/segmentio/encoding/json"
)

// JSON encodes data to rw in JSON format. Returns a pointer to a
// HandlerError if encoding fails.
func JSON(rw http.ResponseWriter, data any) *httperror.HandlerError {
	return JSONWithStatus(rw, data, http.StatusOK)
}

// JSONWithStatus encodes data to rw in JSON format with a specific status code.
// Returns a pointer to a HandlerError if encoding fails.
func JSONWithStatus(rw http.ResponseWriter, data any, status int) *httperror.HandlerError {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)

	enc := json.NewEncoder(rw)
	enc.SetSortMapKeys(false)
	enc.SetAppendNewline(false)

	err := enc.Encode(data)
	if err != nil {
		return httperror.InternalServerError("Unable to write JSON response", err)
	}

	return nil
}

// JSON encodes data to rw in YAML format. Returns a pointer to a
// HandlerError if encoding fails.
func YAML(rw http.ResponseWriter, data any) *httperror.HandlerError {
	rw.Header().Set("Content-Type", "text/yaml")

	strData, ok := data.(string)
	if !ok {
		return httperror.InternalServerError("Unable to write YAML response", errors.New("failed to convert input to string"))
	}

	if _, err := fmt.Fprint(rw, strData); err != nil {
		log.Warn().Err(err).Msg("failed to write YAML response")
	}

	return nil
}

// Empty merely sets the response code to NoContent (204).
func Empty(rw http.ResponseWriter) *httperror.HandlerError {
	rw.WriteHeader(http.StatusNoContent)
	return nil
}

func CopyBody(w http.ResponseWriter, res *http.Response) error {
	var dst io.Writer = w
	if res.ContentLength == -1 {
		rc := http.NewResponseController(w)
		if err := rc.Flush(); err == nil {
			dst = flushWriter{w: w, rc: rc}
		} else if !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}

	_, err := io.Copy(dst, res.Body)

	return err
}

type flushWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err != nil {
		return n, err
	}

	return n, f.rc.Flush()
}

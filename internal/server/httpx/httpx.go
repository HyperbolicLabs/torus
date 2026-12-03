// Package httpx holds small HTTP helpers shared by the public and admin
// listeners.
package httpx

import (
	"compress/gzip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// WriteJSON writes v as JSON with the given status code.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // the status is sent; a failed write means the client left
}

// Error is the body of every JSON error response.
type Error struct {
	Error string `json:"error"`
}

// WriteError writes {"error": msg}.
func WriteError(w http.ResponseWriter, code int, msg string) {
	WriteJSON(w, code, Error{Error: msg})
}

// ReadBody reads at most limit bytes. On failure it writes a 413 or 400
// response and returns ok=false.
func ReadBody(w http.ResponseWriter, r *http.Request, limit int64) (body []byte, ok bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			WriteError(w, http.StatusBadRequest, "reading body: "+err.Error())
		}
		return nil, false
	}
	return body, true
}

// ReadJSON decodes a JSON request body into v. The body may be gzipped
// (Content-Encoding: gzip); limit applies to the decoded bytes, so a small
// compressed body can't expand without bound. On failure it writes a 413,
// 415 or 400 response and returns false.
func ReadJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	body := http.MaxBytesReader(w, r.Body, limit)
	var src io.Reader = body
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(body)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "reading gzip body: "+err.Error())
			return false
		}
		defer zr.Close()
		// One byte past the limit tells "at the limit" from "over it".
		src = io.LimitReader(zr, limit+1)
	default:
		w.Header().Set("Accept-Encoding", "gzip")
		WriteError(w, http.StatusUnsupportedMediaType, "unsupported Content-Encoding "+enc)
		return false
	}
	data, err := io.ReadAll(src)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig), int64(len(data)) > limit:
		WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	case err != nil:
		WriteError(w, http.StatusBadRequest, "reading body: "+err.Error())
		return false
	}
	if err := json.Unmarshal(data, v); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

// Log logs one line per request: method, matched route pattern, status,
// duration and a request ID (also sent as X-Request-Id). It never logs
// client addresses, User-Agent or concrete paths, which carry result IDs.
func Log(log *slog.Logger, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var b [8]byte
		rand.Read(b[:])
		id := hex.EncodeToString(b[:])
		w.Header().Set("X-Request-Id", id)
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		h.ServeHTTP(rec, r)
		pattern := r.Pattern // set by ServeMux on match
		if pattern == "" {
			pattern = "unmatched"
		}
		log.Info("http", "request_id", id, "method", r.Method, "pattern", pattern,
			"status", rec.code, "dur_ms", time.Since(start).Milliseconds())
	})
}

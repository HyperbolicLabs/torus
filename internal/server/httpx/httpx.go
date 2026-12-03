// Package httpx holds small HTTP helpers shared by the public and admin
// listeners.
package httpx

import (
	"compress/gzip"
	"context"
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

// ReadBody reads a request body of at most limit bytes. The body may be
// gzipped (Content-Encoding: gzip), and limit applies to the decoded bytes,
// so a small compressed body can't expand without bound. On failure it
// writes a 413, 415 or 400 response and returns ok=false.
func ReadBody(w http.ResponseWriter, r *http.Request, limit int64) (body []byte, ok bool) {
	raw := http.MaxBytesReader(w, r.Body, limit)
	var src io.Reader = raw
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(raw)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "reading gzip body: "+err.Error())
			return nil, false
		}
		defer zr.Close()
		// One byte past the limit tells "at the limit" from "over it".
		src = io.LimitReader(zr, limit+1)
	default:
		w.Header().Set("Accept-Encoding", "gzip")
		WriteError(w, http.StatusUnsupportedMediaType, "unsupported Content-Encoding "+enc)
		return nil, false
	}
	body, err := io.ReadAll(src)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig), int64(len(body)) > limit:
		WriteError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return nil, false
	case err != nil:
		WriteError(w, http.StatusBadRequest, "reading body: "+err.Error())
		return nil, false
	}
	return body, true
}

// WithTimeout gives each request a deadline. Handlers that pass the
// request's context on (to database queries, say) stop when it passes;
// http.Server's WriteTimeout alone would leave them running. Wrap it
// outside Log: the request it hands on is a copy, and Log must see the one
// ServeMux records the route pattern on.
func WithTimeout(h http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		h.ServeHTTP(w, r.WithContext(ctx))
	})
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

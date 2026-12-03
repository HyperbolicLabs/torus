package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every listener's access log names the route a request matched.
func TestServeLogsRoutes(t *testing.T) {
	var buf bytes.Buffer
	mux := http.NewServeMux()
	mux.HandleFunc("GET /r/{id}", func(http.ResponseWriter, *http.Request) {})
	serve(slog.New(slog.NewTextHandler(&buf, nil)), mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/r/x", nil))
	if !strings.Contains(buf.String(), `pattern="GET /r/{id}"`) {
		t.Errorf("access log: %s", buf.String())
	}
}

package httpx

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLogOmitsClientData(t *testing.T) {
	var buf bytes.Buffer
	mux := http.NewServeMux()
	mux.HandleFunc("GET /r/{id}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Log(slog.New(slog.NewTextHandler(&buf, nil)), mux)

	req := httptest.NewRequest("GET", "/r/secretresultid", nil)
	req.RemoteAddr = "198.51.100.7:4242"
	req.Header.Set("User-Agent", "curl/8.1.2")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	line := buf.String()
	for _, want := range []string{`pattern="GET /r/{id}"`, "status=418", "request_id=" + rec.Header().Get("X-Request-Id")} {
		if !strings.Contains(line, want) {
			t.Errorf("log line missing %q: %s", want, line)
		}
	}
	for _, leak := range []string{"198.51.100.7", "203.0.113.9", "curl", "secretresultid"} {
		if strings.Contains(line, leak) {
			t.Errorf("log line contains %q: %s", leak, line)
		}
	}
}

// WithTimeout outside Log: the handler sees a deadline, and Log still
// records the route the mux matched.
func TestWithTimeoutKeepsLoggedPattern(t *testing.T) {
	var buf bytes.Buffer
	var deadline time.Time
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(_ http.ResponseWriter, r *http.Request) {
		deadline, _ = r.Context().Deadline()
	})
	h := WithTimeout(Log(slog.New(slog.NewTextHandler(&buf, nil)), mux), time.Minute)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
	if d := time.Until(deadline); d <= 0 || d > time.Minute {
		t.Errorf("deadline in %v", d)
	}
	if !strings.Contains(buf.String(), `pattern="GET /healthz"`) {
		t.Errorf("log lost the route: %s", buf.String())
	}
}

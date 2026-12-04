package public

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HyperbolicLabs/torus/internal/store"
)

// Link previews need an absolute image URL on this deployment's site, on
// every page, and the image must be served.
func TestLinkPreview(t *testing.T) {
	f := newFixture(t)
	id := f.submit(t, golden(t), http.StatusCreated).ID
	want := `<meta property="og:image" content="` + baseURL + `/static/og-image.png?v=`
	for _, path := range []string{"/", "/results", "/docs", "/r/" + id, "/r/nosuchresult"} {
		body := f.do("GET", path, nil).Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("%s: no og:image on %s", path, baseURL)
		}
	}
	// Each server names its own site: staging's previews point at staging.
	staging := New(store.NewMemory(), Config{BaseURL: "https://staging.example", Pepper: []byte("p"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	rec := httptest.NewRecorder()
	staging.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(rec.Body.String(), `content="https://staging.example/static/og-image.png?v=`) {
		t.Error("a second server's pages don't name its own site")
	}
	if !strings.Contains(f.do("GET", "/", nil).Body.String(), want) {
		t.Error("a second server changed the first's site")
	}
	img, _ := asset("og-image.png")
	if rec := f.do("GET", img, nil); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("og image: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}

package admin

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HyperbolicLabs/torus/internal/store"
)

func seed(t *testing.T) *store.Memory {
	m := store.NewMemory()
	_, _, _, err := m.Create(context.Background(), &store.NewSubmission{
		Result: store.Result{
			Summary: store.Summary{ID: "abc", ReceivedAt: time.Now(), Status: store.StatusListed, SKU: "H200-SXM", GPUsPerNode: 8, Nodes: 1},
			Payload: []byte(`{}`),
		},
		PayloadDigest: "sha256:x",
		Private:       store.Private{ManageTokenHash: "secret-hash", CheckFailures: []string{"f1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func do(h http.Handler, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestAdmin(t *testing.T) {
	m := seed(t)
	h := New(m, Config{Logger: quiet})
	op := []string{"X-Torus-Operator", "alice"}

	if rec := do(h, "GET", "/admin/v1/submissions", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("missing operator = %d", rec.Code)
	}
	rec := do(h, "GET", "/admin/v1/submissions?status=listed", "", op...)
	var list struct{ Items []Submission }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || len(list.Items[0].CheckFailures) != 1 {
		t.Fatalf("list: %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "secret-hash") {
		t.Error("manage token hash leaked")
	}
	if rec := do(h, "GET", "/admin/v1/submissions/abc", "", op...); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"payload":{}`) {
		t.Errorf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/admin/v1/submissions/abc/status", `{"status":"bogus","reason":"x"}`, op...); rec.Code != 400 {
		t.Errorf("bad status = %d", rec.Code)
	}
	if rec := do(h, "POST", "/admin/v1/submissions/abc/status", `{"status":"hidden"}`, op...); rec.Code != 400 {
		t.Errorf("missing reason = %d", rec.Code)
	}
	if rec := do(h, "POST", "/admin/v1/submissions/abc/status", `{"status":"hidden","reason":"spam"}`, op...); rec.Code != 204 {
		t.Fatalf("set status = %d %s", rec.Code, rec.Body)
	}
	if _, err := m.Get(context.Background(), "abc"); err != store.ErrNotFound {
		t.Errorf("hidden result publicly readable: %v", err)
	}
	if rec := do(h, "DELETE", "/admin/v1/submissions/abc", `{"reason":"abuse"}`, op...); rec.Code != 204 {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, err := m.Get(context.Background(), "abc"); err != store.ErrGone {
		t.Errorf("after delete: %v", err)
	}
	if rec := do(h, "DELETE", "/admin/v1/submissions/abc", `{"reason":"abuse"}`, op...); rec.Code != 404 {
		t.Errorf("second delete = %d", rec.Code)
	}
	acts := m.Actions()
	if len(acts) != 2 || acts[0].Actor != "alice" || acts[0].Action != "status:hidden" || acts[1].Action != "delete" {
		t.Errorf("actions = %+v", acts)
	}
}

func TestAdminReservedActors(t *testing.T) {
	h := New(seed(t), Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	for _, op := range []string{store.ActorRules, store.ActorOwner} {
		if rec := do(h, "GET", "/admin/v1/submissions", "", "X-Torus-Operator", op); rec.Code != 400 {
			t.Errorf("operator %q: %d", op, rec.Code)
		}
	}
}

func TestAdminToken(t *testing.T) {
	h := New(seed(t), Config{Token: "s3cret", Logger: quiet})
	if rec := do(h, "GET", "/admin/v1/submissions", "", "X-Torus-Operator", "a"); rec.Code != 401 {
		t.Errorf("no token = %d", rec.Code)
	}
	if rec := do(h, "GET", "/admin/v1/submissions", "", "X-Torus-Operator", "a", "Authorization", "Bearer wrong"); rec.Code != 401 {
		t.Errorf("wrong token = %d", rec.Code)
	}
	if rec := do(h, "GET", "/admin/v1/submissions", "", "X-Torus-Operator", "a", "Authorization", "Bearer s3cret"); rec.Code != 200 {
		t.Errorf("good token = %d", rec.Code)
	}
}

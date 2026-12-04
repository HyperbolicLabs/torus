// Package authtest is a fake torus site for tests: the device sign-in flow,
// the account endpoints and submissions, as the server contract describes
// them.
package authtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HyperbolicLabs/torus/internal/auth"
)

// Fake answers like a torus site. Set its fields before the first request.
type Fake struct {
	*httptest.Server

	// Polls scripts the answers to POST /v1/device/token, one per poll:
	// "authorization_pending", "slow_down", "access_denied",
	// "expired_token", or "ok". Once they run out, polls succeed.
	Polls []string
	// Token is the access token the flow grants.
	Token     string
	ExpiresAt time.Time
	Owner     auth.Owner
	User      auth.User
	Org       *auth.Org // for GET /v1/me

	mu       sync.Mutex
	revoked  map[string]bool
	client   auth.ClientInfo
	requests []Request
}

// Request is one request the fake saw.
type Request struct {
	Method, Path, Authorization string
	Body                        []byte
}

// New starts a fake site; it is closed when the test ends.
func New(t testing.TB) *Fake {
	f := &Fake{
		Token:     "tat_secret",
		ExpiresAt: time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC),
		Owner:     auth.Owner{Kind: "org", Name: "Acme Labs"},
		User:      auth.User{ID: "user_1", Email: "a@b.c"},
		Org:       &auth.Org{ID: "org_1", Slug: "acme", Name: "Acme Labs", Role: "admin"},
		revoked:   map[string]bool{},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// Revoke makes the site reject token from now on.
func (f *Fake) Revoke(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked[token] = true
}

// Revoked reports whether token was revoked.
func (f *Fake) Revoked(token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revoked[token]
}

// Client is what the last sign-in request said about the machine.
func (f *Fake) Client() auth.ClientInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.client
}

// Requests returns the requests seen so far.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.requests...)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, Request{r.Method, r.URL.Path, r.Header.Get("Authorization"), body})
	w.Header().Set("Content-Type", "application/json")

	bearer, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	validBearer := hasBearer && bearer == f.Token && !f.revoked[bearer]

	switch r.Method + " " + r.URL.Path {
	case "POST /v1/device/code":
		var in struct {
			Client auth.ClientInfo `json:"client"`
		}
		if json.Unmarshal(body, &in) != nil {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid_request"}`)
			return
		}
		f.client = in.Client
		writeJSON(w, http.StatusOK, auth.DeviceCode{
			DeviceCode: "dc_1", UserCode: "BCDF-GHJK",
			VerificationURI:         f.URL + "/device",
			VerificationURIComplete: f.URL + "/device?code=BCDF-GHJK",
			ExpiresIn:               600, Interval: 5,
		})
	case "POST /v1/device/token":
		var in struct {
			DeviceCode string `json:"device_code"`
		}
		if json.Unmarshal(body, &in) != nil || in.DeviceCode != "dc_1" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		answer := "ok"
		if len(f.Polls) > 0 {
			answer, f.Polls = f.Polls[0], f.Polls[1:]
		}
		if answer != "ok" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": answer})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": f.Token, "token_type": "Bearer",
			"expires_at": f.ExpiresAt.Format(time.RFC3339),
			"owner":      f.Owner, "user": f.User,
		})
	case "GET /v1/me":
		if !validBearer {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"userId": f.User.ID, "org": f.Org,
			"token": map[string]any{"id": "tok_1", "expiresAt": f.ExpiresAt.Format(time.RFC3339)},
		})
	case "DELETE /v1/me/tokens/current":
		if !validBearer {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		f.revoked[bearer] = true
		w.WriteHeader(http.StatusNoContent)
	case "POST /v1/submissions":
		switch {
		case hasBearer && !validBearer:
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "token expired or revoked"})
		case validBearer:
			writeJSON(w, http.StatusCreated, map[string]any{
				"id": "r1", "url": f.URL + "/r/r1", "status": "listed", "owner": f.Owner,
			})
		default:
			writeJSON(w, http.StatusCreated, map[string]any{
				"id": "r1", "url": f.URL + "/r/r1", "status": "listed", "manageToken": "tmt_x",
			})
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

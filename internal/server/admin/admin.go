// Package admin is the operator-only listener. It is served on a separate
// address (loopback by default) and is the only code that reads private
// columns.
package admin

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HyperbolicLabs/torus/internal/server/httpx"
	"github.com/HyperbolicLabs/torus/internal/store"
)

const (
	defaultLimit   = 50
	maxLimit       = 500
	maxBody        = 64 << 10
	operatorHeader = "X-Torus-Operator"
)

// Config configures the admin handler.
type Config struct {
	// Token, when set, must be sent as "Authorization: Bearer <token>".
	// Required when the admin listener is not on loopback.
	Token  string
	Logger *slog.Logger
}

type handler struct {
	st  store.Admin
	log *slog.Logger
}

// New returns the admin handler. Every request must name its operator in
// the X-Torus-Operator header; mutations are recorded in admin_actions.
func New(st store.Admin, cfg Config) http.Handler {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	h := &handler{st: st, log: cfg.Logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/v1/submissions", h.list)
	mux.HandleFunc("GET /admin/v1/submissions/{id}", h.get)
	mux.HandleFunc("POST /admin/v1/submissions/{id}/status", h.setStatus)
	mux.HandleFunc("DELETE /admin/v1/submissions/{id}", h.delete)
	return guard(cfg.Token, mux)
}

func guard(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				httpx.WriteError(w, http.StatusUnauthorized, "admin token required")
				return
			}
		}
		switch op := strings.TrimSpace(r.Header.Get(operatorHeader)); op {
		case "":
			httpx.WriteError(w, http.StatusBadRequest, operatorHeader+" header required")
			return
		case store.ActorRules, store.ActorOwner: // reserved for the server and submitters
			httpx.WriteError(w, http.StatusBadRequest, operatorHeader+" "+op+" is reserved")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// Submission is the operator view: public columns plus the private
// projection. The manage token hash is never included.
type Submission struct {
	ID                 string            `json:"id"`
	SubmittedAt        time.Time         `json:"submittedAt"`
	Status             string            `json:"status"`
	SKU                string            `json:"sku"`
	GPUsPerNode        int               `json:"gpusPerNode"`
	Nodes              int               `json:"nodes"`
	HostDigest         string            `json:"hostDigest"`
	FabricDigest       string            `json:"fabricDigest,omitempty"`
	NCCLVersion        string            `json:"ncclVersion"`
	Driver             string            `json:"driver"`
	AllReducePeakBusBW float64           `json:"allReducePeakBusBwGBps"`
	PayloadDigest      string            `json:"payloadDigest"`
	Notes              []string          `json:"notes,omitempty"`
	CheckFailures      []string          `json:"checkFailures"`
	RulesVersion       int               `json:"rulesVersion"`
	PrivateDigests     map[string]string `json:"privateDigests,omitempty"`
	Payload            json.RawMessage   `json:"payload,omitempty"`
}

func view(r store.AdminRecord) Submission {
	s := Submission{
		ID:                 r.ID,
		SubmittedAt:        r.ReceivedAt.UTC(),
		Status:             r.Status,
		SKU:                r.SKU,
		GPUsPerNode:        r.GPUsPerNode,
		Nodes:              r.Nodes,
		HostDigest:         r.HostDigest,
		FabricDigest:       r.FabricDigest,
		NCCLVersion:        r.NCCLVersion,
		Driver:             r.Driver,
		AllReducePeakBusBW: r.AllReducePeakBusBW,
		PayloadDigest:      r.PayloadDigest,
		Notes:              r.Notes,
		CheckFailures:      r.Private.CheckFailures,
		RulesVersion:       r.RulesVersion,
		PrivateDigests:     r.Private.PrivateDigests,
		Payload:            r.Payload,
	}
	if s.CheckFailures == nil {
		s.CheckFailures = []string{}
	}
	return s
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status != "" && !store.ValidStatus(status) {
		httpx.WriteError(w, http.StatusBadRequest, "unknown status")
		return
	}
	limit := defaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			httpx.WriteError(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = min(n, maxLimit)
	}
	recs, err := h.st.AdminList(r.Context(), status, limit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	items := make([]Submission, 0, len(recs))
	for _, rec := range recs {
		items = append(items, view(rec))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	rec, err := h.st.AdminGet(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, view(*rec))
}

type actionRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

func readAction(w http.ResponseWriter, r *http.Request) (actionRequest, bool) {
	var req actionRequest
	body, ok := httpx.ReadBody(w, r, maxBody)
	if !ok {
		return req, false
	}
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return req, false
	}
	if strings.TrimSpace(req.Reason) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "reason required")
		return req, false
	}
	return req, true
}

func (h *handler) setStatus(w http.ResponseWriter, r *http.Request) {
	req, ok := readAction(w, r)
	if !ok {
		return
	}
	if !store.ValidStatus(req.Status) {
		httpx.WriteError(w, http.StatusBadRequest, "status must be listed, unranked, quarantined or hidden")
		return
	}
	id, actor := r.PathValue("id"), r.Header.Get(operatorHeader)
	if err := h.st.SetStatus(r.Context(), id, req.Status, actor, req.Reason); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("admin action", "actor", actor, "action", "status:"+req.Status, "id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	req, ok := readAction(w, r)
	if !ok {
		return
	}
	id, actor := r.PathValue("id"), r.Header.Get(operatorHeader)
	if err := h.st.AdminDelete(r.Context(), id, actor, req.Reason); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("admin action", "actor", actor, "action", "delete", "id", id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "no such submission")
		return
	}
	h.log.Error("admin request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "internal error")
}

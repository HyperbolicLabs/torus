// Package public is the internet-facing listener: the submission API,
// public reads, the pages and install.sh.
//
// It is handed a store.Public, which cannot read operator-only columns, and
// it serializes only the explicit response types below, never stored rows.
// It must not import internal/server/admin (enforced by a test).
package public

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/HyperbolicLabs/torus"
	"github.com/HyperbolicLabs/torus/internal/server/httpx"
	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
	"github.com/HyperbolicLabs/torus/web"
)

// maxSubmissionBytes caps a submission's document, after any gzip
// Content-Encoding is undone (v1alpha1.DefaultLimits).
var maxSubmissionBytes = v1alpha1.DefaultLimits.MaxDocumentBytes

// submitBudget is how many bytes of documents a replica decodes and checks
// at once. Working on a document allocates a few tens of times its size
// (TestLargestClusterFits measures the largest real one), so this bounds
// the memory submissions take. Each submission holds its document's size
// while it is processed, after its body has arrived: a slow upload holds
// nothing, and many ordinary documents fit beside one large one. One that
// doesn't fit is told to retry.
var submitBudget = int64(maxSubmissionBytes)

const (
	// publicListLimit caps anonymous list reads, on the page and in the API
	// alike. Every result stays reachable by its link; seeing the full list
	// is what an account is for (see Config.SignupURL).
	publicListLimit   = 10
	manageTokenPrefix = "tmt_"
)

// Config configures the public handler.
type Config struct {
	// BaseURL prefixes result URLs, e.g. https://torus.hyperbolic.ai. When
	// empty, it is derived from each request.
	BaseURL string
	// Pepper is the root key for every published digest. Required.
	Pepper []byte
	// SignupURL is where the "see every result" call to action points. When
	// empty, the page says accounts are coming soon.
	SignupURL string
	Logger    *slog.Logger
	Now       func() time.Time // for tests
}

type handler struct {
	st   store.Public
	cfg  Config
	log  *slog.Logger
	keys keys
	// submitting holds the bytes of the documents being processed; see
	// submitBudget.
	submitting *semaphore.Weighted
	// site is this deployment's URL as shown in commands; install is
	// install.sh pointed at it.
	site    string
	install []byte
	// pages are the page templates bound to site; see bindSite.
	pages map[*template.Template]*template.Template
}

// New returns the public handler.
func New(st store.Public, cfg Config) http.Handler {
	if len(cfg.Pepper) == 0 {
		panic("public: Config.Pepper is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	h := &handler{
		st:         st,
		cfg:        cfg,
		log:        cfg.Logger,
		keys:       newKeys(cfg.Pepper),
		submitting: semaphore.NewWeighted(submitBudget),
		site:       siteURL(cfg.BaseURL),
	}
	h.install = installFor(h.site)
	h.pages = bindSite(h.site)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/submissions", h.submit)
	mux.HandleFunc("DELETE /v1/submissions/{id}", h.deleteSubmission)
	mux.Handle("GET /v1/results", cors(h.listResults))
	mux.Handle("GET /v1/results/{id}", cors(h.getResult))
	mux.Handle("GET /v1/results/{id}/raw", cors(h.getRaw))
	mux.Handle("GET /v1/skus", cors(h.listSKUs))
	mux.HandleFunc("GET /install.sh", h.installScript)
	mux.HandleFunc("GET /r/{id}", h.resultPage)
	mux.HandleFunc("GET /results", h.resultsPage)
	mux.HandleFunc("GET /compare", h.comparePage)
	mux.HandleFunc("GET /view", h.viewPage)
	mux.HandleFunc("GET /docs", h.docsPage)
	mux.HandleFunc("GET /{$}", h.indexPage)
	mux.Handle("GET /static/", staticHandler(web.Static))
	mux.HandleFunc("GET /favicon.ico", faviconICO)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /readyz", h.readyz)
	return securityHeaders(mux)
}

// Public response types. Keep these explicit: adding a stored column must
// never publish it by accident.

type submitResponse struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Status string `json:"status"`
	// Notes say why an unranked result is not on the public list.
	Notes []string `json:"notes,omitempty"`
	// ManageToken deletes the submission (DELETE /v1/submissions/{id}).
	// It is shown once, when the submission is created; the server keeps
	// only its hash. A repeat of a stored document gets none.
	ManageToken string `json:"manageToken,omitempty"`
}

// ResultCard is one entry of the public result list.
type ResultCard struct {
	ID          string    `json:"id"`
	SubmittedAt time.Time `json:"submittedAt"`
	SKU         string    `json:"sku"`
	GPUsPerNode int       `json:"gpusPerNode"`
	Nodes       int       `json:"nodes"`
	NCCLVersion string    `json:"ncclVersion"`
	Driver      string    `json:"driver"`
	CPUModel    string    `json:"cpuModel,omitempty"`
	CPUSockets  int       `json:"cpuSockets,omitempty"`
	CPUCores    int       `json:"cpuCores,omitempty"`
	MemoryBytes int64     `json:"memoryBytes,omitempty"`
	// Host is "vm", "bare-metal" or "container"; omitted when the client
	// didn't report it. Virtualization is the detector's own answer.
	Host               string  `json:"host,omitempty"`
	Virtualization     string  `json:"virtualization,omitempty"`
	AllReducePeakBusBW float64 `json:"allReducePeakBusBwGBps"`
	URL                string  `json:"url"`
}

// ResultDetail is one result. Submission is the stored document (redacted,
// digests re-keyed) limited to the fields this server's schema knows; /raw
// serves the whole stored document.
type ResultDetail struct {
	ID          string    `json:"id"`
	SubmittedAt time.Time `json:"submittedAt"`
	Status      string    `json:"status"`
	// Notes say why an unranked result is not on the public list.
	Notes      []string             `json:"notes,omitempty"`
	Submission *v1alpha1.Submission `json:"submission"`
}

type skuItem struct {
	SKU   string `json:"sku"`
	Count int    `json:"count"`
}

type listResponse[T any] struct {
	Items []T `json:"items"`
}

func (h *handler) submit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store") // the response carries a manage token
	body, ok := httpx.ReadBody(w, r, int64(maxSubmissionBytes))
	if !ok {
		return
	}
	if !h.submitting.TryAcquire(int64(len(body))) {
		w.Header().Set("Retry-After", "5")
		httpx.WriteError(w, http.StatusServiceUnavailable, "busy; retry shortly")
		return
	}
	defer h.submitting.Release(int64(len(body)))
	var sub v1alpha1.Submission
	if err := json.Unmarshal(body, &sub); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := validate(&sub); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := v1alpha1.ValidateLabels(sub.Metadata.Labels); err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// The stored document is the schema's fields only, re-encoded (fields
	// this server doesn't know are dropped rather than published), then
	// sanitized. Dedupe is on what is stored: two bodies that publish the
	// same document are the same submission.
	canonical, err := json.Marshal(&sub)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	payload, privDigests, err := h.keys.sanitize(canonical)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	a, err := classify(payload)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	token := newManageToken()
	stored := sha256.Sum256(payload)
	now := h.cfg.Now().UTC()

	ns := &store.NewSubmission{
		Result: store.Result{
			Summary: store.Summary{
				ID:                 newID(),
				ReceivedAt:         now,
				Status:             a.Status,
				SKU:                a.SKU,
				GPUsPerNode:        a.GPUsPerNode,
				Nodes:              a.Nodes,
				HostDigest:         h.keys.public("h", sub.Hosts[0].Digest),
				NCCLVersion:        sub.Env.NCCLVersion,
				Driver:             sub.Env.Driver,
				AllReducePeakBusBW: a.AllReducePeak,
			},
			Notes:   a.Notes,
			Payload: payload,
		},
		PayloadDigest: "sha256:" + hex.EncodeToString(stored[:]),
		Private: store.Private{
			ManageTokenHash: hashToken(token),
			CheckFailures:   a.Reasons,
			PrivateDigests:  privDigests,
		},
		RulesVersion: rulesVersion,
	}
	if sub.Fabric != nil && sub.Fabric.Digest != "" {
		ns.FabricDigest = h.keys.public("f", sub.Fabric.Digest)
	}
	if c := sub.Hosts[0].CPU; c != nil {
		ns.CPUModel = cpuName(c)
		ns.CPUSockets, ns.CPUCores = c.Sockets, c.Cores
	}
	if m := sub.Hosts[0].Memory; m != nil {
		ns.MemoryBytes = m.TotalBytes
	}
	ns.Virtualized = strings.ToLower(strings.TrimSpace(sub.Env.Virtualized))
	id, status, created, err := h.st.Create(r.Context(), ns)
	if errors.Is(err, store.ErrGone) {
		httpx.WriteError(w, http.StatusGone, "this document was submitted and then deleted; run the benchmark again to submit a new result")
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	// Counts, not the messages: a document can produce one per run.
	h.log.Info("submission", "id", id, "status", status, "created", created, "sku", ns.SKU,
		"nodes", ns.Nodes, "check_failures", len(a.Reasons), "notes", len(a.Notes))
	resp := submitResponse{ID: id, URL: h.resultURL(r, id), Status: status, Notes: notesFor(status, a)}
	if !created {
		// The same document again: same result, and no token. Only the
		// first submitter controls it.
		httpx.WriteJSON(w, http.StatusOK, resp)
		return
	}
	resp.ManageToken = token
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

func (h *handler) deleteSubmission(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, manageTokenPrefix) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteError(w, http.StatusUnauthorized, "manage token required")
		return
	}
	switch err := h.st.DeleteByOwner(r.Context(), r.PathValue("id"), hashToken(token)); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "no such submission")
	case errors.Is(err, store.ErrGone):
		httpx.WriteError(w, http.StatusGone, "submission deleted")
	case errors.Is(err, store.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "manage token does not match")
	default:
		h.serverError(w, r, err)
	}
}

func (h *handler) listResults(w http.ResponseWriter, r *http.Request) {
	f, err := parseFilter(r.URL.Query())
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	pg, err := h.st.List(r.Context(), f)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	list := pg.Items
	items := make([]ResultCard, 0, len(list))
	for _, s := range list {
		items = append(items, ResultCard{
			ID:                 s.ID,
			SubmittedAt:        s.ReceivedAt.UTC(),
			SKU:                s.SKU,
			GPUsPerNode:        s.GPUsPerNode,
			Nodes:              s.Nodes,
			NCCLVersion:        s.NCCLVersion,
			Driver:             s.Driver,
			CPUModel:           s.CPUModel,
			CPUSockets:         s.CPUSockets,
			CPUCores:           s.CPUCores,
			MemoryBytes:        s.MemoryBytes,
			Host:               hostKind(s.Virtualized),
			Virtualization:     s.Virtualized,
			AllReducePeakBusBW: s.AllReducePeakBusBW,
			URL:                h.resultURL(r, s.ID),
		})
	}
	setPublicCaching(w)
	httpx.WriteJSON(w, http.StatusOK, resultList{Items: items, Total: pg.Total, TotalCapped: pg.More})
}

// resultList is a page of listed results. Total counts the listed results
// matching the filter, up to store.MaxPageTotal; TotalCapped says there are
// more. Anonymous reads return at most publicListLimit.
type resultList struct {
	Items       []ResultCard `json:"items"`
	Total       int          `json:"total"`
	TotalCapped bool         `json:"totalCapped,omitempty"`
}

// fetchResult loads a result and decodes its stored document.
func (h *handler) fetchResult(ctx context.Context, id string) (*store.Result, *v1alpha1.Submission, error) {
	res, err := h.st.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	var sub v1alpha1.Submission
	if err := json.Unmarshal(res.Payload, &sub); err != nil {
		return nil, nil, fmt.Errorf("decode stored payload %s: %w", res.ID, err)
	}
	return res, &sub, nil
}

// resultError writes the JSON response for a failed result lookup.
func (h *handler) resultError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "no such result")
	case errors.Is(err, store.ErrGone):
		httpx.WriteError(w, http.StatusGone, "result deleted")
	default:
		h.serverError(w, r, err)
	}
}

func (h *handler) getResult(w http.ResponseWriter, r *http.Request) {
	res, sub, err := h.fetchResult(r.Context(), r.PathValue("id"))
	if err != nil {
		h.resultError(w, r, err)
		return
	}
	setResultCaching(w, res.Status)
	httpx.WriteJSON(w, http.StatusOK, ResultDetail{
		ID:          res.ID,
		SubmittedAt: res.ReceivedAt.UTC(),
		Status:      res.Status,
		Notes:       res.Notes,
		Submission:  sub,
	})
}

func (h *handler) getRaw(w http.ResponseWriter, r *http.Request) {
	res, err := h.st.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.resultError(w, r, err)
		return
	}
	setResultCaching(w, res.Status)
	w.Header().Set("Content-Type", "application/json")
	w.Write(res.Payload)
}

func (h *handler) listSKUs(w http.ResponseWriter, r *http.Request) {
	skus, err := h.st.SKUs(r.Context())
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	items := make([]skuItem, 0, len(skus))
	for _, s := range skus {
		items = append(items, skuItem{SKU: s.SKU, Count: s.Count})
	}
	setPublicCaching(w)
	httpx.WriteJSON(w, http.StatusOK, listResponse[skuItem]{Items: items})
}

func (h *handler) installScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Write(h.install)
}

// defaultSite is the site install.sh and the landing page name when the
// server has no BaseURL.
const defaultSite = "https://torus.hyperbolic.ai"

// siteURL is the configured BaseURL, or defaultSite. It never comes from a
// request: it is written into a shell script that caches may share.
func siteURL(base string) string {
	if siteRE.MatchString(base) {
		return strings.TrimSuffix(base, "/")
	}
	return defaultSite
}

var siteRE = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]+)?/?$`)

// installFor points install.sh at site, so a run started from this
// deployment's page talks to this deployment.
func installFor(site string) []byte {
	return bytes.Replace(torus.InstallScript, []byte(`:-`+defaultSite+`}"`), []byte(`:-`+site+`}"`), 1)
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.st.Ping(ctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	io.WriteString(w, "ok\n")
}

func (h *handler) resultURL(r *http.Request, id string) string {
	base := h.cfg.BaseURL
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + "/r/" + id
}

func (h *handler) serverError(w http.ResponseWriter, r *http.Request, err error) {
	// The route pattern, not the path: a path can hold an unlisted
	// result's id, which works as its access link.
	h.log.Error("request failed", "method", r.Method, "route", r.Pattern, "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "internal error")
}

// notesFor returns a's public notes when the stored status is unranked. A
// resubmitted document keeps the status it was stored with.
func notesFor(status string, a analysis) []string {
	if status != store.StatusUnranked {
		return nil
	}
	return a.Notes
}

// setPublicCaching is for listed results, lists and the landing page.
func setPublicCaching(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "public, max-age=60, stale-while-revalidate=300")
}

// setResultCaching keeps non-listed results, reachable only by their
// unguessable link, out of caches, search engines and Referer headers.
func setResultCaching(w http.ResponseWriter, status string) {
	if status == store.StatusListed {
		setPublicCaching(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

// cors allows any origin to read the public GET API.
func cors(f http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		f(w, r)
	})
}

// newID returns 128 random bits as 26 lowercase base32 characters, so a
// result's URL can't be guessed.
func newID() string {
	return strings.ToLower(rand.Text())
}

func newManageToken() string {
	var b [32]byte
	rand.Read(b[:])
	return manageTokenPrefix + base64.RawURLEncoding.EncodeToString(b[:])
}

func hashToken(t string) string {
	s := sha256.Sum256([]byte(t))
	return hex.EncodeToString(s[:])
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		hd.Set("Content-Security-Policy", "default-src 'self'; "+
			"style-src 'self' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; "+
			"img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.ServeHTTP(w, r)
	})
}

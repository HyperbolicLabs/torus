package public

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HyperbolicLabs/torus/internal/share"
	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
	"github.com/HyperbolicLabs/torus/web"
)

var funcs = template.FuncMap{
	"asset": asset,
	"host":  hostLabel,
	"isVM":  func(virt string) bool { return hostKind(strings.ToLower(virt)) == "vm" },
	"gbps": func(v float64) string {
		if v <= 0 {
			return "–"
		}
		return fmt.Sprintf("%.1f", v)
	},
	"bytes": humanBytes,
	"mem":   memSize,
	"date":  func(t time.Time) string { return t.UTC().Format("2006-01-02") },
	"time":  func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
	// site is this deployment's URL, for links that must be absolute (the
	// og:image a link preview fetches). Each handler binds its own; see
	// bindSite. This one only lets the templates parse.
	"site": func() string { return defaultSite },
}

var (
	indexTmpl   = parsePage("index.html")
	resultTmpl  = parsePage("result.html")
	resultsTmpl = parsePage("results.html")
	viewTmpl    = parsePage("view.html")
	docsTmpl    = parsePage("docs.html")
	errorTmpl   = parsePage("error.html")
	compareTmpl = parsePage("compare.html")
)

// bindSite clones every page with site returning this deployment's URL.
// The parsed pages above are never executed themselves (a template can't be
// cloned once it has run), only these clones, through handler.page.
func bindSite(site string) map[*template.Template]*template.Template {
	bound := map[*template.Template]*template.Template{}
	for _, t := range pages {
		c := template.Must(t.Clone())
		c.Funcs(template.FuncMap{"site": func() string { return site }})
		bound[t] = c
	}
	return bound
}

// page is t bound to this handler's site.
func (h *handler) page(t *template.Template) *template.Template {
	if b, ok := h.pages[t]; ok {
		return b
	}
	panic("public: page template not made by parsePage")
}

func parsePage(name string) *template.Template {
	t := template.Must(template.New(name).Funcs(funcs).ParseFS(web.Templates, "layout.html", "torus.html", "chart.html", name))
	pages = append(pages, t)
	return t
}

// pages is every template parsePage made, for bindSite.
var pages []*template.Template

type indexView struct {
	Site      string // install.sh is served from Site
	SKUs      []store.SKUCount
	Selected  string
	Results   []store.Summary
	Total     int    // listed results matching the filter, up to store.MaxPageTotal
	More      bool   // more than Total match
	SignupURL string // empty: accounts are not available yet
}

// Hidden is how many listed results the anonymous page leaves out.
func (v indexView) Hidden() int { return v.Total - len(v.Results) }

// TotalText is Total as shown: counting stops at store.MaxPageTotal.
func (v indexView) TotalText() string { return totalText(v.Total, v.More) }

func (h *handler) indexPage(w http.ResponseWriter, r *http.Request) {
	sku := r.URL.Query().Get("sku")
	skus, err := h.st.SKUs(r.Context())
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	pg, err := h.st.List(r.Context(), store.ListFilter{SKU: sku, Limit: publicListLimit})
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	setPublicCaching(w)
	h.render(w, r, indexTmpl, http.StatusOK, indexView{
		Site: h.site, SKUs: skus, Selected: sku, Results: pg.Items,
		Total: pg.Total, More: pg.More, SignupURL: h.cfg.SignupURL,
	})
}

// Choices offered by the /results filters. Any other value still works in
// the query string.
var (
	nodeChoices = []int{1, 2, 4, 8, 16, 32}
	memChoices  = []struct {
		GiB   int
		Label string
	}{{256, "256 GiB"}, {512, "512 GiB"}, {1024, "1 TiB"}, {1536, "1.5 TiB"}, {2048, "2 TiB"}}
)

type resultsView struct {
	Filter store.ListFilter
	MemGiB int
	SKUs   []store.SKUCount
	CPUs   []string
	Nodes  []int
	Mem    []struct {
		GiB   int
		Label string
	}
	Results   []store.Summary
	Total     int
	More      bool
	SignupURL string
	JSONPath  string
}

// Hidden is how many matching results the anonymous page leaves out.
func (v resultsView) Hidden() int { return v.Total - len(v.Results) }

// TotalText is Total as shown: counting stops at store.MaxPageTotal.
func (v resultsView) TotalText() string { return totalText(v.Total, v.More) }

func totalText(n int, more bool) string {
	if more {
		return strconv.Itoa(n) + "+"
	}
	return strconv.Itoa(n)
}

// resultsPage is the full results table with filters.
func (h *handler) resultsPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	q.Del("limit")
	f, err := parseFilter(q)
	if err != nil {
		h.render(w, r, errorTmpl, http.StatusBadRequest, err.Error())
		return
	}
	skus, err := h.st.SKUs(r.Context())
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	cpus, err := h.st.CPUs(r.Context())
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	pg, err := h.st.List(r.Context(), f)
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	json := "/v1/results"
	if enc := q.Encode(); enc != "" {
		json += "?" + enc
	}
	setPublicCaching(w)
	h.render(w, r, resultsTmpl, http.StatusOK, resultsView{
		Filter: f, MemGiB: int(f.MinMemoryBytes >> 30), SKUs: skus, CPUs: cpus,
		Nodes: nodeChoices, Mem: memChoices, Results: pg.Items, Total: pg.Total, More: pg.More,
		SignupURL: h.cfg.SignupURL, JSONPath: json,
	})
}

type runView struct {
	Op, Scope        string
	Ranks, Nodes     int
	PeakBusBW, AlgBW float64
	SizeBytes        int64
	OverBound        bool
}

type resultView struct {
	store.Summary
	Listed   bool
	Unranked bool
	Notes    []string
	Product  string
	Runs     []runView
	Env      v1alpha1.Env
	Compare  string
	Bound    float64
	Labels   map[string]string
	JSONPath string
	CPU      *v1alpha1.CPU // nil when the submitter hid it
	Charts   []chart
	Tables   []sizeTable
}

func (h *handler) resultPage(w http.ResponseWriter, r *http.Request) {
	res, sub, err := h.fetchResult(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		h.render(w, r, errorTmpl, http.StatusNotFound, "No result with that ID.")
		return
	}
	if errors.Is(err, store.ErrGone) {
		h.render(w, r, errorTmpl, http.StatusGone, "This result was deleted.")
		return
	}
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	v := resultView{
		Summary:  res.Summary,
		Listed:   res.Status == store.StatusListed,
		Unranked: res.Status == store.StatusUnranked,
		Notes:    res.Notes,
		Env:      sub.Env,
		Labels:   sub.Metadata.Labels,
		Bound:    intraNodeBusBW[res.SKU],
		JSONPath: "/v1/results/" + res.ID,
	}
	if len(sub.Hosts) > 0 {
		if len(sub.Hosts[0].GPUs) > 0 {
			v.Product = sub.Hosts[0].GPUs[0].Product
		}
		v.CPU = sub.Hosts[0].CPU
	}
	v.Charts = sizeCharts(sub.Runs, res.Nodes)
	v.Tables = sizeTables(sub.Runs, res.Nodes)
	for _, run := range sub.Runs {
		pk := peakOf(run)
		v.Runs = append(v.Runs, runView{
			Op: run.Op, Scope: runScope(run), Ranks: run.Ranks, Nodes: run.Nodes,
			PeakBusBW: pk.BusBW, AlgBW: pk.AlgBW, SizeBytes: pk.SizeBytes,
			OverBound: v.Bound > 0 && pk.BusBW > v.Bound*busBWTolerance,
		})
	}
	if res.AllReducePeakBusBW > 0 {
		le, total, err := h.st.Rank(r.Context(), res.SKU, res.GPUsPerNode, res.Nodes, res.AllReducePeakBusBW, res.ID)
		if err != nil {
			h.pageError(w, r, err)
			return
		}
		v.Compare = compareLine(res.SKU, res.GPUsPerNode, res.Nodes, le, total)
	}
	setResultCaching(w, res.Status)
	h.render(w, r, resultTmpl, http.StatusOK, v)
}

// compareLine places a result among listed results on the same GPU,
// GPUs per node and node count: bus bandwidth depends on all three.
func compareLine(sku string, gpusPerNode, nodes, atOrBelow, total int) string {
	where := fmt.Sprintf("with %d GPU%s × %d node%s", gpusPerNode, plural(gpusPerNode), nodes, plural(nodes))
	if total == 0 {
		return fmt.Sprintf("No other public %s results %s yet. This one sets the baseline.", sku, where)
	}
	pct := int(math.Round(100 * float64(atOrBelow) / float64(total)))
	noun := "result"
	if total != 1 {
		noun = "results"
	}
	return fmt.Sprintf("all_reduce peak busbw is at or above %d%% of %d other public %s %s %s.", pct, total, sku, noun, where)
}

func (h *handler) render(w http.ResponseWriter, r *http.Request, t *template.Template, code int, data any) {
	var buf bytes.Buffer
	if err := h.page(t).ExecuteTemplate(&buf, "layout", data); err != nil {
		h.pageError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	w.Write(buf.Bytes())
}

func (h *handler) pageError(w http.ResponseWriter, r *http.Request, err error) {
	h.log.Error("page failed", "route", r.Pattern, "err", err) // not the path: see serverError
	w.Header().Set("Cache-Control", "no-store")
	var buf bytes.Buffer
	if h.page(errorTmpl).ExecuteTemplate(&buf, "layout", "Something went wrong. Try again shortly.") != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	w.Write(buf.Bytes())
}

// assetVersions maps each static file to a short hash of its content.
// Pages link assets as /static/NAME?v=HASH, so a deploy that changes a file
// changes its URL and no cache keeps serving the old copy.
var assetVersions = hashAssets(web.Static)

func hashAssets(fsys fs.FS) map[string]string {
	v := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		v[path] = hex.EncodeToString(sum[:6])
		return nil
	})
	if err != nil {
		panic(fmt.Sprintf("hash static assets: %v", err))
	}
	return v
}

// asset is the versioned URL of a static file, for templates.
func asset(name string) (string, error) {
	v, ok := assetVersions[name]
	if !ok {
		return "", fmt.Errorf("unknown static asset %q", name)
	}
	return "/static/" + name + "?v=" + v, nil
}

func staticHandler(fsys fs.FS) http.Handler {
	files := http.StripPrefix("/static/", http.FileServerFS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		if v := r.URL.Query().Get("v"); v != "" && v == assetVersions[name] {
			// The URL names this exact content, so it never changes.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		files.ServeHTTP(w, r)
	})
}

// faviconICO answers the browsers and crawlers that fetch /favicon.ico
// without reading the page's icon links. The URL is unversioned, so the
// cache is a day rather than forever.
func faviconICO(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/x-icon")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFileFS(w, r, web.Static, "favicon.ico")
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.0f %ciB", v, "KMGTPE"[exp])
	}
	return fmt.Sprintf("%.1f %ciB", v, "KMGTPE"[exp])
}

// memSize shows installed memory as people quote it. The kernel reports a
// little less than what is installed, so round to two significant figures.
func memSize(n int64) string {
	if n <= 0 {
		return ""
	}
	gib := float64(n) / (1 << 30)
	if gib >= 1000 {
		return fmt.Sprintf("%.1f TiB", gib/1024)
	}
	return fmt.Sprintf("%.0f GiB", gib)
}

// viewPage serves the shell that draws a shared result from the URL
// fragment in the browser. The fragment never reaches the server, so the
// response is the same for every link and can be cached.
// docsPage documents the CLI, the API and self-hosting, with commands that
// point at this deployment.
func (h *handler) docsPage(w http.ResponseWriter, r *http.Request) {
	setPublicCaching(w)
	h.render(w, r, docsTmpl, http.StatusOK, struct{ Site string }{h.site})
}

func (h *handler) viewPage(w http.ResponseWriter, r *http.Request) {
	setPublicCaching(w)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	h.render(w, r, viewTmpl, http.StatusOK, struct{ MaxEncoded int }{share.MaxEncoded})
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

package public

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"time"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
	"github.com/HyperbolicLabs/torus/web"
)

const (
	installCommand = "curl -fsSL https://torus.hyperbolic.ai/install.sh | sh -s -- bench"
)

var funcs = template.FuncMap{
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
}

var (
	indexTmpl  = parsePage("index.html")
	resultTmpl = parsePage("result.html")
	errorTmpl  = parsePage("error.html")
)

func parsePage(name string) *template.Template {
	return template.Must(template.New(name).Funcs(funcs).ParseFS(web.Templates, "layout.html", "torus.html", name))
}

type indexView struct {
	Command   string
	SKUs      []store.SKUCount
	Selected  string
	Results   []store.Summary
	Total     int    // listed results matching the filter
	SignupURL string // empty: accounts are not available yet
}

// Hidden is how many listed results the anonymous page leaves out.
func (v indexView) Hidden() int { return v.Total - len(v.Results) }

func (h *handler) indexPage(w http.ResponseWriter, r *http.Request) {
	sku := r.URL.Query().Get("sku")
	skus, err := h.st.SKUs(r.Context())
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	list, err := h.st.List(r.Context(), store.ListFilter{SKU: sku, Limit: publicListLimit})
	if err != nil {
		h.pageError(w, r, err)
		return
	}
	setPublicCaching(w)
	h.render(w, r, indexTmpl, http.StatusOK, indexView{
		Command: installCommand, SKUs: skus, Selected: sku, Results: list,
		Total: countListed(skus, sku), SignupURL: h.cfg.SignupURL,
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
		le, total, err := h.st.Rank(r.Context(), res.SKU, res.Nodes, res.AllReducePeakBusBW, res.ID)
		if err != nil {
			h.pageError(w, r, err)
			return
		}
		v.Compare = compareLine(res.SKU, res.Nodes, le, total)
	}
	setResultCaching(w, res.Status)
	h.render(w, r, resultTmpl, http.StatusOK, v)
}

func compareLine(sku string, nodes, atOrBelow, total int) string {
	where := fmt.Sprintf("on %d node", nodes)
	if nodes != 1 {
		where += "s"
	}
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
	if err := t.ExecuteTemplate(&buf, "layout", data); err != nil {
		h.pageError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	w.Write(buf.Bytes())
}

func (h *handler) pageError(w http.ResponseWriter, r *http.Request, err error) {
	h.log.Error("page failed", "path", r.URL.Path, "err", err)
	w.Header().Set("Cache-Control", "no-store")
	var buf bytes.Buffer
	if errorTmpl.ExecuteTemplate(&buf, "layout", "Something went wrong. Try again shortly.") != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	w.Write(buf.Bytes())
}

func staticHandler(fsys fs.FS) http.Handler {
	files := http.StripPrefix("/static/", http.FileServerFS(fsys))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		files.ServeHTTP(w, r)
	})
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

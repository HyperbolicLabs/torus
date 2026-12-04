package public

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// /compare puts 2 to 4 results side by side against the first, the
// baseline. It answers three questions, each a layer deeper than the last:
// how far apart are they (a peak table, every collective), where do they
// differ (one collective by message size, and as a share of the
// baseline), and is it a fair comparison (only the settings that differ).

const (
	maxCompare = 4
	// noisePct is how close two numbers must be to read as the same.
	// Repeat runs on one machine differ by about this much.
	noisePct = 2.0
	// Message sizes the small- and large-message summaries cover: small
	// messages are bound by latency, large ones by bandwidth.
	smallMax = 64 << 10
	largeMin = 64 << 20
)

var compareLetters = [maxCompare]string{"A", "B", "C", "D"}

type compareEntry struct {
	store.Summary
	Letter  string
	Slot    int // color, by position: A is always slot 1
	Product string
	Listed  bool
	// URLs: this comparison without the entry, and with it as baseline.
	RemoveURL, BaselineURL string

	sub  *v1alpha1.Submission
	runs map[string]v1alpha1.NCCLRun // the result's headline run per collective
}

// delta is one result against the baseline, said plainly.
type delta struct {
	Text  string // "12% faster", "1.8× slower", "same (±2%)"
	Class string // faster, slower or same; empty when there's nothing to compare
}

type peakCell struct {
	Value string // GB/s
	Delta delta
}

type peakRow struct {
	Op    string
	Cells []peakCell
}

type diffRow struct {
	Letter       string
	Slot         int
	Peak         delta
	Large, Small delta
}

type opTab struct {
	Op      string
	URL     string
	Current bool
}

type entryNotes struct {
	Letter string
	Slot   int
	Notes  []string
}

type suggestion struct {
	store.Summary
	AddURL string
}

type compareView struct {
	Entries []compareEntry
	Missing []string // ids asked for that aren't available
	Base    *compareEntry
	Op      string
	Ops     []opTab
	Peaks   []peakRow
	Diffs   []diffRow
	Charts  []chart
	Table   *sizeTable
	Notes   []entryNotes
	Suggest []suggestion
	CanAdd  bool
	// Large and small summaries' size bounds, for the explanation.
	SmallMax, LargeMin string
}

func (h *handler) comparePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var ids []string
	for _, v := range q["id"] {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(ids, id) && len(ids) < maxCompare {
				ids = append(ids, id)
			}
		}
	}

	v := compareView{SmallMax: shortBytes(smallMax), LargeMin: shortBytes(largeMin)}
	allListed := true
	for _, id := range ids {
		res, sub, err := h.fetchResult(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrGone) {
			v.Missing = append(v.Missing, id)
			continue
		}
		if err != nil {
			h.pageError(w, r, err)
			return
		}
		i := len(v.Entries)
		e := compareEntry{Summary: res.Summary, Letter: compareLetters[i], Slot: i + 1,
			Listed: res.Status == store.StatusListed, sub: sub, runs: map[string]v1alpha1.NCCLRun{}}
		if len(sub.Hosts) > 0 && len(sub.Hosts[0].GPUs) > 0 {
			e.Product = sub.Hosts[0].GPUs[0].Product
		}
		for _, run := range chartRuns(sub.Runs, res.Nodes, 1) {
			e.runs[run.Op] = run
		}
		allListed = allListed && e.Listed
		v.Entries = append(v.Entries, e)
	}

	ok := make([]string, len(v.Entries))
	for i, e := range v.Entries {
		ok[i] = e.ID
	}
	v.Op = pickOp(v.Entries, q.Get("op"))
	for i := range v.Entries {
		e := &v.Entries[i]
		e.RemoveURL = compareURL(slices.Delete(slices.Clone(ok), i, i+1), v.Op)
		if i > 0 {
			e.BaselineURL = compareURL(append([]string{e.ID}, slices.Delete(slices.Clone(ok), i, i+1)...), v.Op)
		}
	}
	if len(v.Entries) > 0 {
		v.Base = &v.Entries[0]
		for _, op := range unionOps(v.Entries) {
			v.Ops = append(v.Ops, opTab{Op: op, URL: compareURL(ok, op), Current: op == v.Op})
		}
		v.Peaks = peakRows(v.Entries)
		if len(v.Entries) > 1 {
			v.Diffs = diffRows(v.Entries, v.Op)
			v.Notes = differences(v.Entries, v.Op)
		}
		v.Charts = compareCharts(v.Entries, v.Op)
		v.Table = compareTable(v.Entries, v.Op)
	}

	if v.CanAdd = len(v.Entries) < maxCompare; v.CanAdd {
		sugg, err := h.suggestions(r, v.Entries, ok, v.Op)
		if err != nil {
			h.pageError(w, r, err)
			return
		}
		v.Suggest = sugg
	}

	// Comparisons of public results cache like the results do. Every
	// combination is a URL, so none of them are for search engines.
	if allListed {
		setPublicCaching(w)
	} else {
		setResultCaching(w, "")
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	h.render(w, r, compareTmpl, http.StatusOK, v)
}

func compareURL(ids []string, op string) string {
	q := url.Values{"id": ids}
	if op != "" {
		q.Set("op", op)
	}
	return "/compare?" + q.Encode()
}

// unionOps lists the collectives any entry ran, baseline's order first.
func unionOps(es []compareEntry) []string {
	var ops []string
	for _, e := range es {
		for op := range e.runs {
			if !slices.Contains(ops, op) {
				ops = append(ops, op)
			}
		}
	}
	slices.SortStableFunc(ops, func(a, b string) int { return slotOrder(a) - slotOrder(b) })
	return ops
}

// pickOp is the collective to chart: the one asked for if the baseline ran
// it, else all_reduce, else the baseline's first.
func pickOp(es []compareEntry, want string) string {
	if len(es) == 0 {
		return ""
	}
	if _, ok := es[0].runs[want]; ok {
		return want
	}
	if _, ok := es[0].runs["all_reduce"]; ok {
		return "all_reduce"
	}
	ops := unionOps(es[:1])
	if len(ops) == 0 {
		return ""
	}
	return ops[0]
}

func peakRows(es []compareEntry) []peakRow {
	var rows []peakRow
	for _, op := range unionOps(es) {
		row := peakRow{Op: op}
		base := peakOf(es[0].runs[op]).BusBW
		for i, e := range es {
			run, ok := e.runs[op]
			if !ok {
				row.Cells = append(row.Cells, peakCell{Value: "–"})
				continue
			}
			p := peakOf(run).BusBW
			c := peakCell{Value: fmt.Sprintf("%.1f", p)}
			if i > 0 && base > 0 && p > 0 {
				c.Delta = speed(p/base, true)
			}
			row.Cells = append(row.Cells, c)
		}
		rows = append(rows, row)
	}
	return rows
}

func diffRows(es []compareEntry, op string) []diffRow {
	base, ok := es[0].runs[op]
	if !ok {
		return nil
	}
	bw := func(s v1alpha1.NCCLStat) float64 { return s.BusBW }
	us := func(s v1alpha1.NCCLStat) float64 { return s.TimeUS }
	var rows []diffRow
	for _, e := range es[1:] {
		d := diffRow{Letter: e.Letter, Slot: e.Slot}
		if run, ok := e.runs[op]; ok {
			if a, b := peakOf(base).BusBW, peakOf(run).BusBW; a > 0 && b > 0 {
				d.Peak = speed(b/a, true)
			}
			if r, n := geoRatio(base.Rows, run.Rows, bw, func(s int64) bool { return s >= largeMin }); n > 0 {
				d.Large = speed(r, true)
			}
			if r, n := geoRatio(base.Rows, run.Rows, us, func(s int64) bool { return s <= smallMax }); n > 0 {
				d.Small = speed(r, false)
			}
		}
		rows = append(rows, d)
	}
	return rows
}

// geoRatio is the geometric mean of b/a over the message sizes both ran
// that keep accepts, and how many sizes that was. A geometric mean is the
// one average of ratios that treats 2× and 0.5× as equal and opposite.
func geoRatio(a, b []v1alpha1.NCCLRow, val func(v1alpha1.NCCLStat) float64, keep func(int64) bool) (float64, int) {
	av := map[int64]float64{}
	for _, row := range a {
		if v := val(row.OutOfPlace); v > 0 && keep(row.SizeBytes) {
			av[row.SizeBytes] = v
		}
	}
	sum, n := 0.0, 0
	for _, row := range b {
		x, ok := av[row.SizeBytes]
		if y := val(row.OutOfPlace); ok && y > 0 {
			sum += math.Log(y / x)
			n++
			delete(av, row.SizeBytes) // a size counts once
		}
	}
	if n == 0 {
		return 0, 0
	}
	return math.Exp(sum / float64(n)), n
}

// speed says how a ratio to the baseline reads: for a bandwidth (higher
// is better) ratio 1.12 is "12% faster"; for a time (lower is better)
// ratio 0.89 is too. Within noisePct it's the same; past 2× it's a factor.
func speed(ratio float64, higherBetter bool) delta {
	if ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		return delta{}
	}
	f := ratio // how many times faster
	if !higherBetter {
		f = 1 / ratio
	}
	pct := (f - 1) * 100
	switch {
	case math.Abs(pct) < noisePct:
		return delta{fmt.Sprintf("same (±%.0f%%)", noisePct), "same"}
	case f >= 2:
		return delta{fmt.Sprintf("%.1f× faster", f), "faster"}
	case f <= 0.5:
		return delta{fmt.Sprintf("%.1f× slower", 1/f), "slower"}
	case pct > 0:
		return delta{pctText(pct) + " faster", "faster"}
	default:
		// slower by the share of the baseline's speed lost
		return delta{pctText((1-f)*100) + " slower", "slower"}
	}
}

func pctText(p float64) string {
	p = math.Abs(p)
	if p < 10 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

func compareCharts(es []compareEntry, op string) []chart {
	bw := func(s v1alpha1.NCCLStat) float64 { return s.BusBW }
	var lines []seriesIn
	for _, e := range es {
		if run, ok := e.runs[op]; ok && len(run.Rows) > 1 {
			lines = append(lines, seriesIn{Label: e.Letter, Slot: e.Slot, Rows: run.Rows})
		}
	}
	if len(lines) == 0 {
		return nil
	}
	out := []chart{build("cmp-busbw", op+" bus bandwidth by message size",
		"Out-of-place bus bandwidth in GB/s against message size for "+op+", one line per result.",
		lines, bw, yScale{}, "GB/s")}

	// Each result as a share of the baseline at every size both ran.
	base, ok := es[0].runs[op]
	if !ok || len(es) < 2 {
		return out
	}
	av := map[int64]float64{}
	for _, row := range base.Rows {
		if row.OutOfPlace.BusBW > 0 {
			av[row.SizeBytes] = row.OutOfPlace.BusBW
		}
	}
	var shares []seriesIn
	for _, e := range es[1:] {
		run, ok := e.runs[op]
		if !ok {
			continue
		}
		s := seriesIn{Label: e.Letter, Slot: e.Slot}
		for _, row := range run.Rows {
			if a := av[row.SizeBytes]; a > 0 && row.OutOfPlace.BusBW > 0 {
				s.Rows = append(s.Rows, v1alpha1.NCCLRow{SizeBytes: row.SizeBytes,
					OutOfPlace: v1alpha1.NCCLStat{BusBW: 100 * row.OutOfPlace.BusBW / a}})
			}
		}
		if len(s.Rows) > 1 {
			shares = append(shares, s)
		}
	}
	if len(shares) > 0 {
		out = append(out, build("cmp-share", op+" bus bandwidth as a percentage of A",
			"Each result's out-of-place bus bandwidth for "+op+" as a percentage of result A's at the same message size. 100 is equal to A; above is faster.",
			shares, bw, yScale{Around: 100, MinSpan: 10, RefLabel: "A = 100"}, "% of A"))
	}
	return out
}

func compareTable(es []compareEntry, op string) *sizeTable {
	t := &sizeTable{Caption: op + " out-of-place bus bandwidth, GB/s"}
	cells := map[int64][]string{}
	var sizes []int64
	for i, e := range es {
		t.Ops = append(t.Ops, e.Letter)
		for _, row := range e.runs[op].Rows {
			if _, ok := cells[row.SizeBytes]; !ok {
				sizes = append(sizes, row.SizeBytes)
				cells[row.SizeBytes] = slices.Repeat([]string{"–"}, len(es))
			}
			cells[row.SizeBytes][i] = readout(row.OutOfPlace.BusBW)
		}
	}
	if len(sizes) == 0 {
		return nil
	}
	slices.Sort(sizes)
	for _, s := range sizes {
		t.Rows = append(t.Rows, sizeRow{Size: humanBytes(s), Vals: cells[s]})
	}
	return t
}

// maxNotes caps the settings listed per result.
const maxNotes = 8

// differences lists, per result, the settings that differ from the
// baseline and can move the numbers. The GPU is what's being compared, so
// it isn't listed.
func differences(es []compareEntry, op string) []entryNotes {
	a := es[0]
	var out []entryNotes
	for _, e := range es[1:] {
		var n []string
		add := func(what, b, av string) {
			if b != av {
				n = append(n, fmt.Sprintf("%s %s (A: %s)", what, orDash(b), orDash(av)))
			}
		}
		add("GPUs × nodes", fmt.Sprintf("%d × %d", e.GPUsPerNode, e.Nodes), fmt.Sprintf("%d × %d", a.GPUsPerNode, a.Nodes))
		add("NCCL", e.sub.Env.NCCLVersion, a.sub.Env.NCCLVersion)
		add("nccl-tests", testsText(e.sub.Env), testsText(a.sub.Env))
		add("driver", e.sub.Env.Driver, a.sub.Env.Driver)
		ea, aa := argMap(e.runs[op].Args), argMap(a.runs[op].Args)
		for _, f := range []struct{ flag, what string }{{"-n", "iterations"}, {"-w", "warm-up iterations"}, {"-b", "smallest size"}, {"-e", "largest size"}} {
			add(f.what, ea[f.flag], aa[f.flag])
		}
		ev, av := e.sub.Env.NCCLVariables, a.sub.Env.NCCLVariables
		keys := slices.Sorted(maps.Keys(ev))
		for k := range av {
			if _, ok := ev[k]; !ok {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			if ev[k] != av[k] {
				add(k, unsetOr(ev, k), unsetOr(av, k))
			}
		}
		if len(n) > maxNotes {
			n = append(n[:maxNotes], fmt.Sprintf("and %d more", len(n)-maxNotes))
		}
		out = append(out, entryNotes{Letter: e.Letter, Slot: e.Slot, Notes: n})
	}
	return out
}

func testsText(env v1alpha1.Env) string {
	s := env.NCCLTestsVersion
	if env.NCCLTestsSource != "" {
		s += " (" + env.NCCLTestsSource + ")"
	}
	return strings.TrimSpace(s)
}

func argMap(args []string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			m[args[i]] = args[i+1]
		}
	}
	return m
}

func unsetOr(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return "unset"
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

// maxSuggest caps the results offered to add.
const maxSuggest = 6

// suggestions offers results to add: the baseline's GPU first, then the
// newest. Only listed results are offered.
func (h *handler) suggestions(r *http.Request, es []compareEntry, ids []string, op string) ([]suggestion, error) {
	var filters []store.ListFilter
	if len(es) > 0 {
		filters = append(filters, store.ListFilter{SKU: es[0].SKU, Sort: store.SortBusBW, Limit: maxSuggest + maxCompare})
	}
	filters = append(filters, store.ListFilter{Limit: maxSuggest + maxCompare})
	var out []suggestion
	for _, f := range filters {
		pg, err := h.st.List(r.Context(), f)
		if err != nil {
			return nil, err
		}
		for _, s := range pg.Items {
			if len(out) == maxSuggest {
				return out, nil
			}
			if slices.Contains(ids, s.ID) || slices.ContainsFunc(out, func(o suggestion) bool { return o.ID == s.ID }) {
				continue
			}
			out = append(out, suggestion{Summary: s, AddURL: compareURL(append(slices.Clone(ids), s.ID), op)})
		}
	}
	return out, nil
}

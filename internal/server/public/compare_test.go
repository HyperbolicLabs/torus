package public

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

func TestSpeed(t *testing.T) {
	for _, tc := range []struct {
		ratio        float64
		higherBetter bool
		want         string
	}{
		{1.0, true, "same (±2%)"},
		{1.019, true, "same (±2%)"},
		{0.981, true, "same (±2%)"},
		{1.12, true, "12% faster"},
		{1.05, true, "5.0% faster"},
		{0.8, true, "20% slower"},
		{3.9, true, "3.9× faster"},
		{0.1, true, "10.0× slower"},
		{0.8, false, "25% faster"}, // 20% less time is 1.25× the speed
		{1.25, false, "20% slower"},
		{0.25, false, "4.0× faster"},
	} {
		if got := speed(tc.ratio, tc.higherBetter).Text; got != tc.want {
			t.Errorf("speed(%v, %v) = %q, want %q", tc.ratio, tc.higherBetter, got, tc.want)
		}
	}
	for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if d := speed(bad, true); d.Text != "" {
			t.Errorf("speed(%v) = %q, want nothing", bad, d.Text)
		}
	}
}

func rowsOf(pairs ...float64) []v1alpha1.NCCLRow {
	var rows []v1alpha1.NCCLRow
	for i := 0; i+1 < len(pairs); i += 2 {
		rows = append(rows, v1alpha1.NCCLRow{SizeBytes: int64(pairs[i]), OutOfPlace: v1alpha1.NCCLStat{BusBW: pairs[i+1]}})
	}
	return rows
}

func TestGeoRatio(t *testing.T) {
	bw := func(s v1alpha1.NCCLStat) float64 { return s.BusBW }
	all := func(int64) bool { return true }
	// 2× at one size and 0.5× at another cancel out.
	if r, n := geoRatio(rowsOf(1, 10, 2, 10), rowsOf(1, 20, 2, 5), bw, all); n != 2 || math.Abs(r-1) > 1e-12 {
		t.Errorf("2× and 0.5×: %v over %d sizes, want 1 over 2", r, n)
	}
	// Only sizes both ran, with values, count; and only those keep accepts.
	r, n := geoRatio(rowsOf(1, 10, 2, 10, 4, 0), rowsOf(2, 30, 4, 9, 8, 9), bw, all)
	if n != 1 || math.Abs(r-3) > 1e-12 {
		t.Errorf("shared sizes: %v over %d, want 3 over 1", r, n)
	}
	if _, n := geoRatio(rowsOf(1, 10), rowsOf(1, 20), bw, func(s int64) bool { return s > 1 }); n != 0 {
		t.Errorf("filtered out, but %d sizes counted", n)
	}
	// A size listed twice counts once.
	if r, n := geoRatio(rowsOf(1, 10), rowsOf(1, 20, 1, 40), bw, all); n != 1 || r != 2 {
		t.Errorf("duplicate size: %v over %d, want 2 over 1", r, n)
	}
}

// slowerDoc is the golden result at 80% of its speed: bandwidth × 0.8, time
// ÷ 0.8, with a label so it is a different document.
func slowerDoc(t *testing.T, label string) []byte {
	return mutate(t, func(d map[string]any) {
		d["metadata"].(map[string]any)["labels"] = map[string]any{"variant": label}
		for _, run := range runs(d) {
			for _, row := range run["rows"].([]any) {
				for _, k := range []string{"outOfPlace", "inPlace"} {
					st := row.(map[string]any)[k].(map[string]any)
					st["busBwGBps"] = st["busBwGBps"].(float64) * 0.8
					st["algBwGBps"] = st["algBwGBps"].(float64) * 0.8
					st["timeUs"] = st["timeUs"].(float64) / 0.8
				}
			}
		}
	})
}

func TestComparePage(t *testing.T) {
	f := newFixture(t)
	a := f.submit(t, golden(t), http.StatusCreated).ID
	sb := f.submit(t, slowerDoc(t, "b"), http.StatusCreated)
	b := sb.ID

	rec := f.do("GET", "/compare?id="+a+"&id="+b, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /compare = %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`class="cmp-card"`, "baseline",
		"20% slower",                        // bandwidth × 0.8, every collective
		`id="cmp-busbw-t"`,                  // bandwidth by size
		`id="cmp-share-t"`,                  // as a share of A
		"Same settings as A.",               // labels are tags, not settings
		"/compare?id=" + b + "&amp;id=" + a, // make B the baseline
	} {
		if !strings.Contains(body, want) {
			t.Errorf("compare page lacks %q", want)
		}
	}
	// Time ÷ 0.8 is the same 20% slower, not 25%.
	if strings.Contains(body, "25% slower") {
		t.Error("a time ratio of 1.25 shown as 25% slower")
	}
	if got := strings.Count(body, `class="cmp-card"`); got != 2 {
		t.Errorf("%d cards, want 2", got)
	}
	// B runs below what its GPU should, so it isn't listed: a page showing
	// it is kept out of shared caches, like B's own page.
	wantCache := "public"
	if sb.Status != store.StatusListed {
		wantCache = "no-store"
	}
	if rec.Header().Get("X-Robots-Tag") != "noindex" || !strings.Contains(rec.Header().Get("Cache-Control"), wantCache) {
		t.Errorf("B %s; headers: robots %q, cache %q, want %q", sb.Status, rec.Header().Get("X-Robots-Tag"), rec.Header().Get("Cache-Control"), wantCache)
	}
	// Two listed results compare publicly.
	c := f.submit(t, mutate(t, func(d map[string]any) {
		d["metadata"].(map[string]any)["labels"] = map[string]any{"variant": "c"}
	}), http.StatusCreated)
	if c.Status == store.StatusListed {
		rec := f.do("GET", "/compare?id="+a+"&id="+c.ID, nil)
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "public") {
			t.Errorf("listed results: cache %q, want public", cc)
		}
	}
}

func TestCompareInputs(t *testing.T) {
	f := newFixture(t)
	listed := f.submit(t, golden(t), http.StatusCreated).ID // only listed results are suggested
	var ids []string
	for i := range maxCompare + 1 {
		ids = append(ids, f.submit(t, slowerDoc(t, fmt.Sprint(i)), http.StatusCreated).ID)
	}
	for name, tc := range map[string]struct {
		query string
		cards int
		want  string
	}{
		"empty":         {"", 0, "Pick two to four results"},
		"one":           {"id=" + ids[0], 1, "Add at least one more"},
		"capped":        {"id=" + strings.Join(ids, "&id="), maxCompare, ""},
		"comma list":    {"id=" + ids[0] + "," + ids[1], 2, ""},
		"duplicates":    {"id=" + ids[0] + "&id=" + ids[0] + "&id=" + ids[1], 2, ""},
		"unknown id":    {"id=" + ids[0] + "&id=nosuchresult", 1, "Not available"},
		"bad op":        {"id=" + ids[0] + "&id=" + ids[1] + "&op=%3Cb%3E", 2, `aria-current="page">all_reduce`},
		"chosen op":     {"id=" + ids[0] + "&id=" + ids[1] + "&op=sendrecv", 2, "How each differs from A on sendrecv"},
		"suggests more": {"id=" + ids[0], 1, `href="/r/` + listed + `"`},
	} {
		rec := f.do("GET", "/compare?"+tc.query, nil)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d", name, rec.Code)
			continue
		}
		if got := strings.Count(body, `class="cmp-card"`); got != tc.cards {
			t.Errorf("%s: %d cards, want %d", name, got, tc.cards)
		}
		if tc.want != "" && !strings.Contains(body, tc.want) {
			t.Errorf("%s: page lacks %q", name, tc.want)
		}
	}
}

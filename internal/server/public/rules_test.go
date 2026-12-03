package public

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

func loadPayload(t *testing.T, name string) *v1alpha1.Submission {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/payloads/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var s v1alpha1.Submission
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// ncclPrint rounds v as nccl-tests prints it at width (getFloatStr in
// nccl-tests' src/util.cu).
func ncclPrint(v float64, width int) float64 {
	for _, f := range []string{"%*.2f", "%*.1f", "%*.0f"} {
		if str := fmt.Sprintf(f, width, v); len(str) <= width {
			r, _ := strconv.ParseFloat(strings.TrimSpace(str), 64)
			return r
		}
	}
	f := "%*.0e"
	if width >= 7 {
		f = "%*.1e"
	}
	r, _ := strconv.ParseFloat(strings.TrimSpace(fmt.Sprintf(f, width, v)), 64)
	return r
}

// reprint rewrites a row's bandwidths from its size and time, as nccl-tests
// computes and prints them for op over n ranks.
func reprint(op string, n int, size int64, st *v1alpha1.NCCLStat) {
	f, _ := busBWFactor(op, n)
	alg := float64(size) / (st.TimeUS * 1e3)
	st.TimeUS = ncclPrint(st.TimeUS, timeWidth)
	st.AlgBW = ncclPrint(alg, bwWidth)
	st.BusBW = ncclPrint(alg*f, bwWidth)
}

// eachStat calls fn on every printed stat of s.
func eachStat(s *v1alpha1.Submission, fn func(r *v1alpha1.NCCLRun, size int64, st *v1alpha1.NCCLStat)) {
	for i := range s.Runs {
		r := &s.Runs[i]
		for j := range r.Rows {
			row := &r.Rows[j]
			fn(r, row.SizeBytes, &row.OutOfPlace)
			fn(r, row.SizeBytes, &row.InPlace)
		}
	}
}

// rerank reprints a run as nccl-tests would for n ranks.
func rerank(r *v1alpha1.NCCLRun, n int) {
	r.Ranks = n
	for j := range r.Rows {
		reprint(r.Op, n, r.Rows[j].SizeBytes, &r.Rows[j].OutOfPlace)
		reprint(r.Op, n, r.Rows[j].SizeBytes, &r.Rows[j].InPlace)
	}
}

// singleGPU turns the golden 8-GPU result into what nccl-tests prints on a
// one-GPU host: every run has one rank, so only sendrecv (factor 1) keeps a
// nonzero busbw.
func singleGPU(t *testing.T, sku string) *v1alpha1.Submission {
	s := loadPayload(t, "h200-sxm-8gpu.json")
	s.Hosts[0].GPUs = s.Hosts[0].GPUs[:1]
	s.Hosts[0].GPUs[0].SKU = sku
	for i := range s.Runs {
		rerank(&s.Runs[i], 1)
	}
	return s
}

// slower makes every run k times slower and reprints it: a consistent
// result from a slower machine (k < 1 is a faster one).
func slower(s *v1alpha1.Submission, k float64) {
	eachStat(s, func(r *v1alpha1.NCCLRun, size int64, st *v1alpha1.NCCLStat) {
		st.TimeUS *= k
		reprint(r.Op, r.Ranks, size, st)
	})
}

// The real results are what nccl-tests printed; reprinting them from size
// and time must reproduce them, or the helpers above (and the rule) model
// nccl-tests wrongly.
func TestReprintMatchesNCCLTests(t *testing.T) {
	for _, name := range []string{"h200-sxm-8gpu.json", "h200-sxm-2x8gpu.json"} {
		s := loadPayload(t, name)
		slower(s, 1)
		if a := analyze(s); a.Status != store.StatusListed {
			t.Errorf("%s reprinted: %s %q", name, a.Status, a.Reasons)
		}
	}
}

func TestHalfULP(t *testing.T) {
	for _, c := range []struct {
		v     float64
		width int
		want  float64
	}{
		{0, 6, 0.005}, {479.65, 6, 0.005}, {1869.7, 6, 0.05}, {344435, 6, 0.5},
		{1e7, 6, 5e6}, {3e6, 6, 5e5}, {3997.64, 7, 0.005}, {12345.6, 7, 0.05},
	} {
		if got := halfULP(c.v, c.width); math.Abs(got-c.want) > 1e-12*c.want {
			t.Errorf("halfULP(%g, %d) = %g, want %g", c.v, c.width, got, c.want)
		}
	}
}

func TestAnalyzeRealResultsAreListed(t *testing.T) {
	for _, name := range []string{"h200-sxm-8gpu.json", "h200-sxm-2x8gpu.json"} {
		a := analyze(loadPayload(t, name))
		if a.Status != store.StatusListed || len(a.Notes) > 0 || len(a.Reasons) > 0 {
			t.Errorf("%s: status %s, notes %q, reasons %q", name, a.Status, a.Notes, a.Reasons)
		}
		if a.AllReducePeak < 470 || a.AllReducePeak > 500 {
			t.Errorf("%s: headline all_reduce %.1f GB/s", name, a.AllReducePeak)
		}
	}
	// The 2-node headline is the fabric all_reduce, not a host baseline.
	if a := analyze(loadPayload(t, "h200-sxm-2x8gpu.json")); a.Nodes != 2 || a.AllReducePeak < 485 {
		t.Errorf("2-node headline: nodes %d, all_reduce %.1f", a.Nodes, a.AllReducePeak)
	}
}

// A PCIe GPU at PCIe speeds is a real result like any other.
func TestAnalyzePCIeResultIsListed(t *testing.T) {
	s := loadPayload(t, "h200-sxm-8gpu.json")
	for i := range s.Hosts[0].GPUs {
		s.Hosts[0].GPUs[i].SKU = "RTX-PRO-6000"
	}
	slower(s, 13) // ~480 GB/s down to ~37, as measured on 8× RTX PRO 6000
	if a := analyze(s); a.Status != store.StatusListed {
		t.Fatalf("status %s, notes %q, reasons %q", a.Status, a.Notes, a.Reasons)
	}
}

// One GPU is unranked whatever its model: H100 used to be quarantined (its
// one-rank sendrecv beat the PCIe bound) and H200 listed (no bound known).
func TestAnalyzeSingleGPUIsUnranked(t *testing.T) {
	for _, sku := range []string{"H100-PCIe", "H200-PCIe", "H200-SXM"} {
		a := analyze(singleGPU(t, sku))
		if a.Status != store.StatusUnranked || len(a.Reasons) > 0 {
			t.Errorf("%s: status %s, reasons %q", sku, a.Status, a.Reasons)
		}
		if !hasPrefix(a.Notes, "One GPU has no interconnect") {
			t.Errorf("%s: notes %q", sku, a.Notes)
		}
		if a.AllReducePeak != 0 {
			t.Errorf("%s: headline %.1f from a one-rank run", sku, a.AllReducePeak)
		}
	}
}

func TestAnalyzeQuarantinesTampering(t *testing.T) {
	cases := map[string]struct {
		edit func(s *v1alpha1.Submission)
		want string
	}{
		"busbw raised": {func(s *v1alpha1.Submission) {
			s.Runs[0].Rows[30].OutOfPlace.BusBW *= 1.2
		}, "isn't algbw"},
		"algbw and busbw raised, time kept": {func(s *v1alpha1.Submission) {
			st := &s.Runs[0].Rows[30].OutOfPlace
			st.AlgBW *= 1.2
			st.BusBW *= 1.2
		}, "doesn't match size/time"},
		"one GPU relabelled as eight": {func(s *v1alpha1.Submission) {
			*s = *singleGPU(t, "H200-SXM")
			gpus := loadPayload(t, "h200-sxm-8gpu.json").Hosts[0].GPUs
			s.Hosts[0].GPUs = gpus
			for i := range s.Runs {
				s.Runs[i].Ranks = 8
			}
		}, "isn't algbw"},
		"ranks don't match hosts": {func(s *v1alpha1.Submission) {
			rerank(&s.Runs[0], 4)
		}, "4 ranks on 1 nodes, hosts give 8"},
		"fabric run on one host": {func(s *v1alpha1.Submission) {
			s.Runs[0].Scope = v1alpha1.ScopeFabric
		}, "fabric run on a single host"},
		"hosts with different GPU counts": {func(s *v1alpha1.Submission) {
			*s = *loadPayload(t, "h200-sxm-2x8gpu.json")
			s.Hosts[1].GPUs = s.Hosts[1].GPUs[:4]
		}, "hosts[1] has 4 GPUs"},
		"faster than NVLink, consistently": {func(s *v1alpha1.Submission) {
			slower(s, 0.5)
		}, "exceeds 480 GB/s bound"},
		"wrong results": {func(s *v1alpha1.Submission) {
			s.Runs[1].Rows[3].InPlace.Wrong = 2
		}, "wrong results"},
		"negative time": {func(s *v1alpha1.Submission) {
			s.Runs[2].Rows[5].OutOfPlace.TimeUS = -1
		}, "non-finite or negative"},
		"mixed SKUs": {func(s *v1alpha1.Submission) {
			s.Hosts[0].GPUs[3].SKU = "H100-SXM"
		}, "mixed GPU SKUs"},
		"invalid SKU": {func(s *v1alpha1.Submission) {
			for i := range s.Hosts[0].GPUs {
				s.Hosts[0].GPUs[i].SKU = "<script>"
			}
		}, "invalid sku"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := loadPayload(t, "h200-sxm-8gpu.json")
			c.edit(s)
			a := analyze(s)
			if a.Status != store.StatusQuarantined || !contains(a.Reasons, c.want) {
				t.Errorf("status %s, reasons %q; want quarantined with %q", a.Status, a.Reasons, c.want)
			}
		})
	}
}

func TestAnalyzeUnranked(t *testing.T) {
	cases := map[string]struct {
		edit func(s *v1alpha1.Submission)
		want string
	}{
		"unknown SKU": {func(s *v1alpha1.Submission) {
			for i := range s.Hosts[0].GPUs {
				s.Hosts[0].GPUs[i].SKU = "X1000-SXM"
			}
		}, "No bandwidth bound is known for X1000-SXM"},
		"correctness check off": {func(s *v1alpha1.Submission) {
			for i := range s.Runs[2].Rows {
				s.Runs[2].Rows[i].OutOfPlace.Wrong = -1
				s.Runs[2].Rows[i].InPlace.Wrong = -1
			}
		}, "reduce_scatter ran without nccl-tests' correctness check"},
		// alltoall and sendrecv have no in-place check: N/A there is normal,
		// and the golden result has it.
		"no all_reduce": {func(s *v1alpha1.Submission) {
			s.Runs = s.Runs[1:]
		}, "No all_reduce across all 8 GPUs"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := loadPayload(t, "h200-sxm-8gpu.json")
			c.edit(s)
			a := analyze(s)
			if a.Status != store.StatusUnranked || !hasPrefix(a.Notes, c.want) || len(a.Reasons) > 0 {
				t.Errorf("status %s, notes %q, reasons %q; want unranked with %q", a.Status, a.Notes, a.Reasons, c.want)
			}
		})
	}
}

// Quarantine outranks unranked, so a bad document can't hide behind a
// harmless note.
func TestAnalyzeQuarantineOutranksUnranked(t *testing.T) {
	s := singleGPU(t, "H200-PCIe")
	s.Runs[4].Rows[10].OutOfPlace.BusBW *= 3
	if a := analyze(s); a.Status != store.StatusQuarantined || len(a.Notes) == 0 {
		t.Errorf("status %s, notes %q, reasons %q", a.Status, a.Notes, a.Reasons)
	}
}

func TestBusBWFactor(t *testing.T) {
	for _, c := range []struct {
		op   string
		n    int
		want float64
	}{
		{"all_reduce", 8, 1.75}, {"all_reduce", 1, 0}, {"all_gather", 16, 0.9375},
		{"reduce_scatter", 2, 0.5}, {"alltoall", 8, 0.875}, {"sendrecv", 16, 1},
	} {
		if got, ok := busBWFactor(c.op, c.n); !ok || got != c.want {
			t.Errorf("%s n=%d: %v %v, want %v", c.op, c.n, got, ok, c.want)
		}
	}
	if _, ok := busBWFactor("hypercube", 8); ok {
		t.Error("unknown op has a factor")
	}
}

func contains(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func hasPrefix(list []string, p string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

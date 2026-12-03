package public

import (
	"fmt"
	"math"
	"strconv"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// The server decides what a submission is from the submission alone, with
// the rules below. Each rule reads the document and reports findings; it
// never trusts client-side summaries such as peakBusBwGBps. A finding has a
// severity:
//
//   - unranked: the data is plausible, but it is not a comparable
//     interconnect measurement (one GPU, a GPU with no known bound, an
//     unchecked run). The result is reachable by link, never listed, and its
//     page says why. These reasons are public.
//   - quarantine: the data contradicts itself or physics (rows that don't
//     follow nccl-tests' formulas, ranks that don't match the hosts, busbw
//     over the interconnect's bound, wrong results). Reachable by link only;
//     the reasons are kept for operators.
//
// Quarantine outranks unranked. A new rule is one function in rules plus a
// test.

// rulesVersion identifies the rules below. Bump it whenever a change can
// change any stored verdict (a new rule, a new bound, a new threshold):
// servers reclassify every submission stored under an older version that no
// operator has acted on (reclassify.go).
const rulesVersion = 1

type severity int

const (
	sevUnranked severity = iota + 1
	sevQuarantine
)

type finding struct {
	sev severity
	msg string
}

// shape is the hardware a submission declares, from its hosts.
type shape struct {
	sku         string
	gpusPerNode int
	nodes       int
}

func (h shape) gpus() int { return h.gpusPerNode * h.nodes }

type rule func(s *v1alpha1.Submission, h shape) []finding

var rules = []rule{
	ruleSKU,
	ruleUniformHosts,
	ruleRanks,
	ruleRowsConsistent,
	ruleCorrectness,
	ruleBound,
	ruleHeadline,
}

func quarantinef(format string, a ...any) finding {
	return finding{sevQuarantine, fmt.Sprintf(format, a...)}
}

func unrankedf(format string, a ...any) finding {
	return finding{sevUnranked, fmt.Sprintf(format, a...)}
}

// ruleSKU: the SKU must be well formed and the same on every GPU. A SKU
// with no known interconnect bound can't be checked against physics, so it
// is not ranked until its bound is added (skus.go).
func ruleSKU(s *v1alpha1.Submission, h shape) []finding {
	if !skuRE.MatchString(h.sku) {
		return []finding{quarantinef("invalid sku")}
	}
	var out []finding
	if mixedSKUs(s) {
		out = append(out, quarantinef("mixed GPU SKUs"))
	}
	if _, ok := intraNodeBusBW[h.sku]; !ok {
		out = append(out, unrankedf("No bandwidth bound is known for %s yet, so its numbers can't be checked.", h.sku))
	}
	return out
}

// ruleUniformHosts: every host in a multi-node result has the same number
// of GPUs, as the fabric runs assume.
func ruleUniformHosts(s *v1alpha1.Submission, h shape) []finding {
	for i, host := range s.Hosts {
		if len(host.GPUs) != h.gpusPerNode {
			return []finding{quarantinef("hosts[%d] has %d GPUs, hosts[0] has %d", i, len(host.GPUs), h.gpusPerNode)}
		}
	}
	return nil
}

// ruleRanks: each run's ranks and nodes must match the hosts it ran on. A
// host run spans one host's GPUs; a fabric run spans every GPU.
func ruleRanks(s *v1alpha1.Submission, h shape) []finding {
	var out []finding
	for _, r := range s.Runs {
		wantRanks, wantNodes := h.gpusPerNode, 1
		if runScope(r) == v1alpha1.ScopeFabric {
			wantRanks, wantNodes = h.gpus(), h.nodes
			if h.nodes < 2 {
				out = append(out, quarantinef("%s: fabric run on a single host", r.Op))
				continue
			}
		}
		if r.Ranks != wantRanks || r.Nodes != wantNodes {
			out = append(out, quarantinef("%s %s: %d ranks on %d nodes, hosts give %d on %d",
				r.Op, runScope(r), r.Ranks, r.Nodes, wantRanks, wantNodes))
		}
	}
	return out
}

// busBWFactor is nccl-tests' bus bandwidth factor for an op over n ranks
// (nccl-tests doc/PERFORMANCE.md): busbw = algbw × factor. ok is false for
// ops torus doesn't know, which are not consistency-checked.
func busBWFactor(op string, n int) (f float64, ok bool) {
	if n < 1 {
		return 0, false
	}
	switch op {
	case "all_reduce":
		return 2 * float64(n-1) / float64(n), true
	case "all_gather", "reduce_scatter", "alltoall":
		return float64(n-1) / float64(n), true
	case "sendrecv", "broadcast", "reduce":
		return 1, true
	}
	return 0, false
}

// nccl-tests prints each number in a fixed width (time 7, bandwidths 6),
// with as many decimals as fit: %.2f, else %.1f, else %.0f, else
// scientific (%.1e at width 7, %.0e below); see getFloatStr in nccl-tests'
// src/util.cu. A printed value v therefore stands for the interval
// v ± halfULP(v, width), and the consistency checks compare intervals, so
// they are exact about rounding at every magnitude and need no fudge factor.
const (
	timeWidth = 7
	bwWidth   = 6
)

// halfULP is half the last printed digit of v at nccl-tests' width.
func halfULP(v float64, width int) float64 {
	for _, d := range []int{2, 1, 0} {
		if len(strconv.FormatFloat(v, 'f', d, 64)) <= width {
			return 0.5 * math.Pow10(-d)
		}
	}
	prec := 0
	if width >= 7 {
		prec = 1
	}
	exp := math.Floor(math.Log10(math.Abs(v)))
	return 0.5 * math.Pow10(int(exp)-prec)
}

// interval is a closed range of reals.
type interval struct{ lo, hi float64 }

func printed(v float64, width int) interval {
	h := halfULP(v, width)
	return interval{v - h, v + h}
}

func (a interval) scale(k float64) interval { return interval{a.lo * k, a.hi * k} }

// overlaps allows a relative 1e-9 for float arithmetic, nothing more.
func (a interval) overlaps(b interval) bool {
	eps := 1e-9 * math.Max(math.Abs(a.hi), math.Abs(b.hi))
	return a.lo <= b.hi+eps && b.lo <= a.hi+eps
}

// ruleRowsConsistent: every row follows nccl-tests' own arithmetic:
// algbw = size / time, and busbw = algbw × the op's factor for the run's
// ranks. Editing a bandwidth, a time or the rank count breaks one of them.
func ruleRowsConsistent(s *v1alpha1.Submission, _ shape) []finding {
	var out []finding
	for _, r := range s.Runs {
		factor, known := busBWFactor(r.Op, r.Ranks)
		if msg := inconsistentRow(r, factor, known); msg != "" {
			out = append(out, quarantinef("%s %s: %s", r.Op, runScope(r), msg))
		}
	}
	return out
}

func inconsistentRow(r v1alpha1.NCCLRun, factor float64, known bool) string {
	for _, row := range r.Rows {
		for _, st := range []v1alpha1.NCCLStat{row.OutOfPlace, row.InPlace} {
			for _, v := range []float64{st.TimeUS, st.AlgBW, st.BusBW} {
				if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
					return fmt.Sprintf("non-finite or negative value at %d bytes", row.SizeBytes)
				}
			}
			// Size 0 is real: nccl-tests prints it for collectives whose
			// per-rank count rounds to zero, with zero bandwidth.
			if row.SizeBytes < 0 {
				return "negative size"
			}
			alg := printed(st.AlgBW, bwWidth)
			// algbw = size / time, in GB/s from bytes and µs. A printed time
			// of 0.00 bounds algbw only from below.
			t := printed(st.TimeUS, timeWidth)
			size := float64(row.SizeBytes)
			want := interval{size / (t.hi * 1e3), math.Inf(1)}
			if t.lo > 0 {
				want.hi = size / (t.lo * 1e3)
			}
			if !alg.overlaps(want) {
				return fmt.Sprintf("algbw %g GB/s at %d bytes doesn't match size/time (%g µs)", st.AlgBW, row.SizeBytes, st.TimeUS)
			}
			if known && !printed(st.BusBW, bwWidth).overlaps(alg.scale(factor)) {
				return fmt.Sprintf("busbw %g GB/s at %d bytes isn't algbw × %.4g for %d ranks",
					st.BusBW, row.SizeBytes, factor, r.Ranks)
			}
		}
	}
	return ""
}

// ruleCorrectness: nccl-tests checks every result (-c 1). Wrong results in
// either column quarantine. nccl-tests prints N/A (wrong = -1) for in-place
// where an op has no in-place check (alltoall, sendrecv), but always checks
// out-of-place unless the check is off (-c 0): a run with unchecked
// out-of-place rows proves nothing about correctness, so it isn't ranked.
func ruleCorrectness(s *v1alpha1.Submission, _ shape) []finding {
	var out []finding
	for _, r := range s.Runs {
		var wrong, unchecked bool
		for _, row := range r.Rows {
			wrong = wrong || row.OutOfPlace.Wrong > 0 || row.InPlace.Wrong > 0
			unchecked = unchecked || row.OutOfPlace.Wrong < 0
		}
		switch {
		case wrong:
			out = append(out, quarantinef("%s: nccl-tests reported wrong results", r.Op))
		case unchecked:
			out = append(out, unrankedf("%s ran without nccl-tests' correctness check.", r.Op))
		}
	}
	return out
}

// ruleBound: no run beats the intra-node interconnect, the fastest link a
// collective can use. Single-rank runs move no data between GPUs and are
// not measurements of anything, so they are not bounded (ruleHeadline
// unranks a result made only of them).
func ruleBound(s *v1alpha1.Submission, h shape) []finding {
	bound, ok := intraNodeBusBW[h.sku]
	if !ok {
		return nil
	}
	var out []finding
	for _, r := range s.Runs {
		if r.Ranks < 2 {
			continue
		}
		if p := peakOf(r); p.BusBW > bound*busBWTolerance {
			out = append(out, quarantinef("%s: peak busbw %.1f GB/s exceeds %.0f GB/s bound for %s",
				r.Op, p.BusBW, bound, h.sku))
		}
	}
	return out
}

// ruleHeadline: a ranked result needs its headline: an all_reduce at the
// result's own scope across at least two GPUs. One GPU has no interconnect
// to measure.
func ruleHeadline(s *v1alpha1.Submission, h shape) []finding {
	if h.gpus() < 2 {
		return []finding{unrankedf("One GPU has no interconnect to measure.")}
	}
	if headlineRun(s, h) == nil {
		return []finding{unrankedf("No all_reduce across all %d GPUs.", h.gpus())}
	}
	return nil
}

// headlineRun is the best all_reduce at the result's scope across at least
// two GPUs, or nil.
func headlineRun(s *v1alpha1.Submission, h shape) *v1alpha1.NCCLRun {
	scope := headlineScope(h.nodes)
	var best *v1alpha1.NCCLRun
	for i, r := range s.Runs {
		if r.Op != "all_reduce" || runScope(r) != scope || r.Ranks < 2 {
			continue
		}
		if best == nil || peakOf(r).BusBW > peakOf(*best).BusBW {
			best = &s.Runs[i]
		}
	}
	return best
}

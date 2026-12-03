package public

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// validate rejects submissions the server can't make sense of (HTTP 400).
func validate(s *v1alpha1.Submission) error {
	if s.APIVersion != v1alpha1.APIVersion {
		return fmt.Errorf("apiVersion must be %q", v1alpha1.APIVersion)
	}
	if s.Kind != v1alpha1.KindNCCLResult {
		return fmt.Errorf("kind must be %q", v1alpha1.KindNCCLResult)
	}
	if len(s.Hosts) == 0 {
		return errors.New("at least one host is required")
	}
	for i, h := range s.Hosts {
		if len(h.GPUs) == 0 {
			return fmt.Errorf("hosts[%d] has no GPUs", i)
		}
	}
	for _, r := range s.Runs {
		if len(r.Rows) > 0 {
			return nil
		}
	}
	return errors.New("at least one run with rows is required")
}

var (
	slugRE  = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	labelRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)
)

const maxLabels = 8

// validateLabels enforces label shape (HTTP 422). Labels are published
// verbatim, so they are kept short and boring.
func validateLabels(labels map[string]string) error {
	if len(labels) > maxLabels {
		return fmt.Errorf("at most %d labels are allowed", maxLabels)
	}
	for k, v := range labels {
		if !labelRE.MatchString(k) || !labelRE.MatchString(v) {
			return fmt.Errorf("label %q: keys and values must match %s", k, labelRE)
		}
	}
	return nil
}

const redacted = "<redacted>"

// ncclAllowed lists NCCL variables whose values are published. Names ending
// in "_" are prefixes. Every other value is replaced by "<redacted>": the
// client redacts too, but the server doesn't rely on it.
var ncclAllowed = []string{
	"NCCL_ALGO", "NCCL_PROTO", "NCCL_IB_", "NCCL_NET_GDR_", "NCCL_P2P_",
	"NCCL_NVLS_ENABLE", "NCCL_CROSS_NIC", "NCCL_MIN_NCHANNELS", "NCCL_MAX_NCHANNELS",
	"NCCL_BUFFSIZE", "NCCL_NTHREADS", "NCCL_COLLNET_ENABLE",
	"NCCL_NCHANNELS_PER_NET_PEER", "NCCL_MIN_CTAS", "NCCL_MAX_CTAS",
	"NCCL_PXN_DISABLE", "NCCL_SHM_DISABLE", "NCCL_CUMEM_ENABLE", "NCCL_NET_SHARED_BUFFERS",
}

func ncclVariableAllowed(name string) bool {
	for _, bad := range []string{"IFNAME", "ADDR", "HOST"} {
		if strings.Contains(name, bad) {
			return false
		}
	}
	for _, a := range ncclAllowed {
		if name == a || strings.HasSuffix(a, "_") && strings.HasPrefix(name, a) {
			return true
		}
	}
	return false
}

// runPeak is a run's best row, recomputed from the rows.
type runPeak struct {
	BusBW, AlgBW float64 // GB/s
	SizeBytes    int64
}

func peakOf(r v1alpha1.NCCLRun) runPeak {
	var p runPeak
	for _, row := range r.Rows {
		for _, st := range []v1alpha1.NCCLStat{row.OutOfPlace, row.InPlace} {
			if st.BusBW > p.BusBW {
				p = runPeak{BusBW: st.BusBW, AlgBW: st.AlgBW, SizeBytes: row.SizeBytes}
			}
		}
	}
	return p
}

// headlineScope is the run scope that represents the submission as a whole.
func headlineScope(nodes int) string {
	if nodes > 1 {
		return v1alpha1.ScopeFabric
	}
	return v1alpha1.ScopeHost
}

func runScope(r v1alpha1.NCCLRun) string {
	if r.Scope == "" {
		return v1alpha1.ScopeHost // clients older than the scope field
	}
	return r.Scope
}

var skuRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// analysis is what the server derives from a valid submission.
type analysis struct {
	SKU                string
	GPUsPerNode, Nodes int
	AllReducePeak      float64 // GB/s; 0 when there is no all_reduce run
	// Reasons lists failed auto-checks. Any reason quarantines the result.
	Reasons []string
}

// analyze recomputes summaries from rows and runs the public auto-checks.
// It never trusts client-side summaries such as peakBusBwGBps.
func analyze(s *v1alpha1.Submission) analysis {
	a := analysis{
		SKU:         s.Hosts[0].GPUs[0].SKU,
		GPUsPerNode: len(s.Hosts[0].GPUs),
		Nodes:       len(s.Hosts),
	}
	if !skuRE.MatchString(a.SKU) {
		a.Reasons = append(a.Reasons, "invalid sku")
		a.SKU = "UNKNOWN"
	}
	if mixedSKUs(s) {
		a.Reasons = append(a.Reasons, "mixed GPU SKUs")
	}
	bound, hasBound := intraNodeBusBW[a.SKU]
	scope := headlineScope(a.Nodes)
	for _, r := range s.Runs {
		p := peakOf(r)
		if math.IsNaN(p.BusBW) || math.IsInf(p.BusBW, 0) {
			a.Reasons = append(a.Reasons, fmt.Sprintf("%s: non-finite busbw", r.Op))
			continue
		}
		if hasBound && p.BusBW > bound*busBWTolerance {
			a.Reasons = append(a.Reasons, fmt.Sprintf("%s: peak busbw %.1f GB/s exceeds %.0f GB/s bound for %s",
				r.Op, p.BusBW, bound, a.SKU))
		}
		for _, row := range r.Rows {
			if row.OutOfPlace.Wrong > 0 || row.InPlace.Wrong > 0 {
				a.Reasons = append(a.Reasons, fmt.Sprintf("%s: nccl-tests reported wrong results", r.Op))
				break
			}
		}
		if r.Op == "all_reduce" && runScope(r) == scope && p.BusBW > a.AllReducePeak {
			a.AllReducePeak = p.BusBW
		}
	}
	return a
}

func mixedSKUs(s *v1alpha1.Submission) bool {
	for _, h := range s.Hosts {
		for _, g := range h.GPUs {
			if g.SKU != s.Hosts[0].GPUs[0].SKU {
				return true
			}
		}
	}
	return false
}

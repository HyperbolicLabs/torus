package public

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// validate rejects submissions the server can't make sense of (HTTP 400):
// the wrong kind of document, or one outside the limits below.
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
	if err := checkLimits(s); err != nil {
		return err
	}
	for _, r := range s.Runs {
		if len(r.Rows) > 0 {
			return nil
		}
	}
	return errors.New("at least one run with rows is required")
}

// Limits on a submission's shape. A document is published as given, and
// rendering and checking it costs time in proportion to its parts, so every
// part has a ceiling. Each is generous next to what torus produces: one
// host with 8 GPUs and 16 components, five collectives of about 32 sizes
// (8 B to 16 GiB doubling), and per-host baselines on multi-node runs.
const (
	maxHosts         = 256 // 2,048 GPUs at 8 per host
	maxGPUsPerHost   = 72  // an NVL72 rack's GPUs seen as one host
	maxComponents    = 256
	maxNICs          = 64
	maxRuns          = maxHosts + 32 // a baseline per host, plus the collectives
	maxRowsPerRun    = 128
	maxArgs          = 64
	maxNCCLVariables = 64
	maxText          = 128      // any one string, unless noted
	maxTopology      = 32 << 10 // nvidia-smi topo -m, which grows with GPUs and NICs
	// Physical ceilings, far beyond any real link or run. A value past one
	// is not a measurement, and it would break the charts' scales.
	maxBW     = 1e6            // GB/s
	maxTimeUS = 1e12           // µs: about 11 days
	maxSize   = int64(1) << 50 // bytes
	maxRanks  = 1 << 16
	maxCount  = 1 << 20 // sockets, cores, threads and the like
	maxMemory = int64(1) << 50
	maxPowerW = 1e5
)

// Fields shown on every list are version strings; they are held to a
// version's alphabet so a result can't carry prose or links onto them.
var versionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_()~ -]{0,63}$`)

var opRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

type limitCheck struct{ err error }

func (c *limitCheck) failf(format string, a ...any) {
	if c.err == nil {
		c.err = fmt.Errorf(format, a...)
	}
}

func (c *limitCheck) count(field string, n, limit int) {
	if n > limit {
		c.failf("%s: %d entries, at most %d are allowed", field, n, limit)
	}
}

// text checks a free-text field: valid UTF-8 without control characters
// (newlines and tabs only where multiline is set), at most limit bytes.
func (c *limitCheck) text(field, s string, limit int, multiline bool) {
	if len(s) > limit {
		c.failf("%s: longer than %d bytes", field, limit)
		return
	}
	if !utf8.ValidString(s) {
		c.failf("%s: not valid UTF-8", field)
		return
	}
	for _, r := range s {
		if unicode.IsControl(r) && (!multiline || (r != '\n' && r != '\t' && r != '\r')) {
			c.failf("%s: contains control characters", field)
			return
		}
	}
}

func (c *limitCheck) version(field, s string) {
	if s != "" && !versionRE.MatchString(s) {
		c.failf("%s: must match %s", field, versionRE)
	}
}

func (c *limitCheck) number(field string, v, limit float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > limit {
		c.failf("%s: %g is out of range", field, v)
	}
}

func checkLimits(s *v1alpha1.Submission) error {
	var c limitCheck
	c.version("metadata.clientVersion", s.Metadata.ClientVersion)
	c.count("hosts", len(s.Hosts), maxHosts)
	if s.Fabric != nil {
		c.text("fabric.digest", s.Fabric.Digest, maxText, false)
		c.text("fabric.discovery", s.Fabric.Discovery, maxText, false)
		c.number("fabric.nodes", float64(s.Fabric.Nodes), maxRanks)
	}
	for i, h := range s.Hosts {
		at := func(f string) string { return fmt.Sprintf("hosts[%d].%s", i, f) }
		c.text(at("digest"), h.Digest, maxText, false)
		c.text(at("topology"), h.Topology, maxTopology, true)
		c.count(at("gpus"), len(h.GPUs), maxGPUsPerHost)
		c.count(at("components"), len(h.Components), maxComponents)
		c.count(at("nics"), len(h.NICs), maxNICs)
		for _, g := range h.GPUs {
			for _, f := range []string{g.Product, g.SKU, g.Architecture, g.PCIBusID, g.Digest} {
				c.text(at("gpus"), f, maxText, false)
			}
			c.number(at("gpus.memoryMiB"), float64(g.MemoryMiB), float64(maxMemory))
			c.number(at("gpus.powerLimitW"), g.PowerLimitW, maxPowerW)
		}
		for _, k := range h.Components {
			c.text(at("components"), k.Kind, maxText, false)
			c.text(at("components"), k.Digest, maxText, false)
		}
		for _, n := range h.NICs {
			for _, f := range []string{n.Name, n.LinkType, n.Digest} {
				c.text(at("nics"), f, maxText, false)
			}
			c.number(at("nics.rateGbps"), float64(n.RateGbps), maxBW)
		}
		if p := h.CPU; p != nil {
			c.text(at("cpu.model"), p.Model, maxText, false)
			c.text(at("cpu.vendor"), p.Vendor, maxText, false)
			for _, n := range []int{p.Family, p.ModelID, p.Sockets, p.Cores, p.Threads, p.NUMANodes} {
				c.number(at("cpu"), float64(n), maxCount)
			}
		}
		if m := h.Memory; m != nil {
			c.number(at("memory.totalBytes"), float64(m.TotalBytes), float64(maxMemory))
		}
	}
	e := s.Env
	for f, v := range map[string]string{"kernel": e.Kernel, "os": e.OS, "ncclTestsSource": e.NCCLTestsSource, "virtualized": e.Virtualized} {
		c.text("environment."+f, v, maxText, false)
	}
	for f, v := range map[string]string{"driver": e.Driver, "cuda": e.CUDA, "ncclVersion": e.NCCLVersion, "ncclTestsVersion": e.NCCLTestsVersion} {
		c.version("environment."+f, v)
	}
	c.count("environment.ncclVariables", len(e.NCCLVariables), maxNCCLVariables)
	for k, v := range e.NCCLVariables {
		c.text("environment.ncclVariables", k, maxText, false)
		c.text("environment.ncclVariables["+k+"]", v, maxNCCLValue, false)
	}
	c.count("runs", len(s.Runs), maxRuns)
	for i, r := range s.Runs {
		at := func(f string) string { return fmt.Sprintf("runs[%d].%s", i, f) }
		if !opRE.MatchString(r.Op) {
			c.failf("%s: must match %s", at("op"), opRE)
		}
		if r.Scope != "" && r.Scope != v1alpha1.ScopeHost && r.Scope != v1alpha1.ScopeFabric {
			c.failf("%s: must be %q or %q", at("scope"), v1alpha1.ScopeHost, v1alpha1.ScopeFabric)
		}
		c.text(at("hostDigest"), r.HostDigest, maxText, false)
		c.count(at("args"), len(r.Args), maxArgs)
		for _, a := range r.Args {
			c.text(at("args"), a, maxText, false)
		}
		c.version(at("ncclVersion"), r.NCCLVersion)
		c.version(at("ncclTestsVersion"), r.TestsVersion)
		c.number(at("ranks"), float64(r.Ranks), maxRanks)
		c.number(at("nodes"), float64(r.Nodes), maxRanks)
		c.number(at("avgBusBwGBps"), r.AvgBusBW, maxBW)
		c.number(at("peakBusBwGBps"), r.PeakBusBW, maxBW)
		c.number(at("durationSec"), r.DurationSec, maxTimeUS)
		c.count(at("rows"), len(r.Rows), maxRowsPerRun)
		for _, row := range r.Rows {
			c.text(at("rows.type"), row.Type, maxText, false)
			c.text(at("rows.redop"), row.RedOp, maxText, false)
			c.number(at("rows.sizeBytes"), float64(row.SizeBytes), float64(maxSize))
			c.number(at("rows.count"), float64(row.Count), float64(maxSize))
			for _, st := range []v1alpha1.NCCLStat{row.OutOfPlace, row.InPlace} {
				c.number(at("rows.timeUs"), st.TimeUS, maxTimeUS)
				c.number(at("rows.algBwGBps"), st.AlgBW, maxBW)
				c.number(at("rows.busBwGBps"), st.BusBW, maxBW)
			}
		}
		if c.err != nil {
			break
		}
	}
	return c.err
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

// NCCL variables are published as set, so a result shows the configuration
// that produced it. A value is replaced by "<redacted>" only when it may
// identify a machine or network: by name (interfaces, addresses, hosts,
// bootstrap IDs, file paths) or by content (a path or an IPv4 address). The
// client redacts too, but the server doesn't rely on it.
var (
	ncclSensitiveName = []string{"IFNAME", "ADDR", "HOST", "COMM_ID", "FILE", "PATH"}
	ipv4RE            = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)
)

const maxNCCLValue = 256

func ncclVariablePublic(name, value string) bool {
	if !strings.HasPrefix(name, "NCCL_") {
		return false
	}
	for _, bad := range ncclSensitiveName {
		if strings.Contains(name, bad) {
			return false
		}
	}
	return len(value) <= maxNCCLValue && !strings.Contains(value, "/") && !ipv4RE.MatchString(value)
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
	AllReducePeak      float64 // GB/s; 0 when there is no headline all_reduce
	Status             string  // store.StatusListed, StatusUnranked or StatusQuarantined
	// Notes are the public reasons a result is unranked.
	Notes []string
	// Reasons are the failed checks that quarantine a result; operator-only.
	Reasons []string
}

// analyze runs the rules (rules.go) and recomputes the headline from rows.
func analyze(s *v1alpha1.Submission) analysis {
	h := shape{
		sku:         s.Hosts[0].GPUs[0].SKU,
		gpusPerNode: len(s.Hosts[0].GPUs),
		nodes:       len(s.Hosts),
	}
	a := analysis{SKU: h.sku, GPUsPerNode: h.gpusPerNode, Nodes: h.nodes, Status: store.StatusListed}
	for _, rule := range rules {
		for _, f := range rule(s, h) {
			switch f.sev {
			case sevQuarantine:
				a.Reasons = append(a.Reasons, f.msg)
			case sevUnranked:
				a.Notes = append(a.Notes, f.msg)
			}
		}
	}
	switch {
	case len(a.Reasons) > 0:
		a.Status = store.StatusQuarantined
	case len(a.Notes) > 0:
		a.Status = store.StatusUnranked
	}
	if !skuRE.MatchString(a.SKU) {
		a.SKU = "UNKNOWN"
	}
	if r := headlineRun(s, h); r != nil {
		if p := peakOf(*r); !math.IsNaN(p.BusBW) && !math.IsInf(p.BusBW, 0) {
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

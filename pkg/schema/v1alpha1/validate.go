package v1alpha1

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"unicode"
	"unicode/utf8"
)

// Limits bounds a submission part by part. A document is published as
// given, and checking and rendering it costs time in proportion to its
// parts, so a server takes only documents within its limits. Clients check
// against the same limits before they post.
type Limits struct {
	// MaxDocumentBytes caps the encoded document, before any compression
	// in transit.
	MaxDocumentBytes int
	MaxHosts         int
	MaxGPUsPerHost   int
	MaxComponents    int // per host
	MaxNICs          int // per host
	MaxRuns          int
	MaxRowsPerRun    int
	MaxArgs          int // per run
	MaxNCCLVariables int
	MaxText          int // bytes in any one string, except the topology
	MaxTopology      int // bytes of nvidia-smi topo -m output, per host
}

// DefaultLimits is what torus servers accept. Each limit is generous next
// to what the torus CLI produces: a host is 8 GPUs and 16 components, and
// a run is five collectives of about 32 sizes (8 B to 16 GiB doubling),
// plus on multi-node runs a baseline all_reduce per host. One host comes
// to about 85 KB, and each further host adds about 15 KB.
var DefaultLimits = Limits{
	MaxDocumentBytes: 8 << 20, // 256 hosts is about 3.3 MB
	MaxHosts:         256,     // 2,048 GPUs at 8 per host
	MaxGPUsPerHost:   72,      // an NVL72 rack's GPUs seen as one host
	MaxComponents:    256,
	MaxNICs:          64,
	MaxRuns:          256 + 32, // a baseline per host, plus the collectives
	MaxRowsPerRun:    128,
	MaxArgs:          64,
	MaxNCCLVariables: 64,
	MaxText:          128,
	MaxTopology:      32 << 10,
}

// Physical ceilings: far beyond any real link, run or machine. A value past
// one is not a measurement, and would break any scale it is drawn on.
const (
	maxBW          = 1e6 // GB/s
	maxTimeUS      = 1e12
	maxDurationSec = 1e7 // about 115 days
	maxBytes       = 1 << 50
	maxRanks       = 1 << 20
	maxCount       = 1 << 20 // sockets, cores, threads, NUMA nodes, CPUID values
	maxPowerW      = 1e5
)

// maxReported caps the problems one Validate error lists.
const maxReported = 10

var (
	// Version fields are shown on every result list, so they are held to a
	// version's alphabet: no prose and no links.
	versionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_()~ -]{0,63}$`)
	opRE      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

// Validate reports every way s is not a well-formed submission within l:
// the wrong apiVersion or kind, missing hosts, GPUs or rows, a part over
// its limit, a malformed string, or a number that can't be a measurement.
// The error joins up to ten problems, each naming its field.
func (s *Submission) Validate(l Limits) error {
	var v validator
	if s.APIVersion != APIVersion {
		v.addf("apiVersion", "must be %q", APIVersion)
	}
	if s.Kind != KindNCCLResult {
		v.addf("kind", "must be %q", KindNCCLResult)
	}
	v.version("metadata.clientVersion", s.Metadata.ClientVersion)

	if len(s.Hosts) == 0 {
		v.addf("hosts", "at least one host is required")
	}
	if v.count("hosts", len(s.Hosts), l.MaxHosts) {
		for i := range s.Hosts {
			v.host(fmt.Sprintf("hosts[%d]", i), &s.Hosts[i], l)
		}
	}
	if f := s.Fabric; f != nil {
		v.text("fabric.digest", f.Digest, l.MaxText, false)
		v.text("fabric.discovery", f.Discovery, l.MaxText, false)
		v.number("fabric.nodes", float64(f.Nodes), maxRanks)
	}
	v.env(&s.Env, l)

	withRows := false
	if v.count("runs", len(s.Runs), l.MaxRuns) {
		for i := range s.Runs {
			v.run(fmt.Sprintf("runs[%d]", i), &s.Runs[i], l)
			withRows = withRows || len(s.Runs[i].Rows) > 0
		}
	}
	if !withRows {
		v.addf("runs", "at least one run with rows is required")
	}
	return v.err()
}

func (v *validator) host(at string, h *Host, l Limits) {
	if len(h.GPUs) == 0 {
		v.addf(at+".gpus", "the host has no GPUs")
	}
	v.text(at+".digest", h.Digest, l.MaxText, false)
	v.text(at+".topology", h.Topology, l.MaxTopology, true)
	if v.count(at+".gpus", len(h.GPUs), l.MaxGPUsPerHost) {
		for i, g := range h.GPUs {
			at := fmt.Sprintf("%s.gpus[%d]", at, i)
			v.text(at+".product", g.Product, l.MaxText, false)
			v.text(at+".sku", g.SKU, l.MaxText, false)
			v.text(at+".architecture", g.Architecture, l.MaxText, false)
			v.text(at+".pciBusId", g.PCIBusID, l.MaxText, false)
			v.text(at+".digest", g.Digest, l.MaxText, false)
			v.number(at+".memoryMiB", float64(g.MemoryMiB), maxBytes)
			v.number(at+".powerLimitW", g.PowerLimitW, maxPowerW)
		}
	}
	if v.count(at+".components", len(h.Components), l.MaxComponents) {
		for i, c := range h.Components {
			at := fmt.Sprintf("%s.components[%d]", at, i)
			v.text(at+".kind", c.Kind, l.MaxText, false)
			v.text(at+".digest", c.Digest, l.MaxText, false)
		}
	}
	if v.count(at+".nics", len(h.NICs), l.MaxNICs) {
		for i, n := range h.NICs {
			at := fmt.Sprintf("%s.nics[%d]", at, i)
			v.text(at+".name", n.Name, l.MaxText, false)
			v.text(at+".linkType", n.LinkType, l.MaxText, false)
			v.text(at+".digest", n.Digest, l.MaxText, false)
			v.number(at+".rateGbps", float64(n.RateGbps), maxBW)
		}
	}
	if c := h.CPU; c != nil {
		v.text(at+".cpu.model", c.Model, l.MaxText, false)
		v.text(at+".cpu.vendor", c.Vendor, l.MaxText, false)
		v.number(at+".cpu.family", float64(c.Family), maxCount)
		v.number(at+".cpu.modelId", float64(c.ModelID), maxCount)
		v.number(at+".cpu.sockets", float64(c.Sockets), maxCount)
		v.number(at+".cpu.cores", float64(c.Cores), maxCount)
		v.number(at+".cpu.threads", float64(c.Threads), maxCount)
		v.number(at+".cpu.numaNodes", float64(c.NUMANodes), maxCount)
	}
	if m := h.Memory; m != nil {
		v.number(at+".memory.totalBytes", float64(m.TotalBytes), maxBytes)
	}
}

func (v *validator) env(e *Env, l Limits) {
	v.text("environment.kernel", e.Kernel, l.MaxText, false)
	v.text("environment.os", e.OS, l.MaxText, false)
	v.text("environment.ncclTestsSource", e.NCCLTestsSource, l.MaxText, false)
	v.text("environment.virtualized", e.Virtualized, l.MaxText, false)
	v.version("environment.driver", e.Driver)
	v.version("environment.cuda", e.CUDA)
	v.version("environment.ncclVersion", e.NCCLVersion)
	v.version("environment.ncclTestsVersion", e.NCCLTestsVersion)
	// Only the names: servers decide which values to publish, and redact
	// the rest rather than refuse them.
	if v.count("environment.ncclVariables", len(e.NCCLVariables), l.MaxNCCLVariables) {
		for _, k := range slices.Sorted(maps.Keys(e.NCCLVariables)) {
			v.text("environment.ncclVariables", k, l.MaxText, false)
		}
	}
}

func (v *validator) run(at string, r *NCCLRun, l Limits) {
	if !opRE.MatchString(r.Op) {
		v.addf(at+".op", "must match %s", opRE)
	}
	if r.Scope != "" && r.Scope != ScopeHost && r.Scope != ScopeFabric {
		v.addf(at+".scope", "must be %q or %q", ScopeHost, ScopeFabric)
	}
	v.text(at+".hostDigest", r.HostDigest, l.MaxText, false)
	if v.count(at+".args", len(r.Args), l.MaxArgs) {
		for i, a := range r.Args {
			v.text(fmt.Sprintf("%s.args[%d]", at, i), a, l.MaxText, false)
		}
	}
	v.version(at+".ncclVersion", r.NCCLVersion)
	v.version(at+".ncclTestsVersion", r.TestsVersion)
	v.number(at+".ranks", float64(r.Ranks), maxRanks)
	v.number(at+".nodes", float64(r.Nodes), maxRanks)
	v.number(at+".avgBusBwGBps", r.AvgBusBW, maxBW)
	v.number(at+".peakBusBwGBps", r.PeakBusBW, maxBW)
	v.number(at+".durationSec", r.DurationSec, maxDurationSec)
	if !v.count(at+".rows", len(r.Rows), l.MaxRowsPerRun) {
		return
	}
	for i := range r.Rows {
		row := &r.Rows[i]
		at := fmt.Sprintf("%s.rows[%d]", at, i)
		v.text(at+".type", row.Type, l.MaxText, false)
		v.text(at+".redop", row.RedOp, l.MaxText, false)
		v.number(at+".sizeBytes", float64(row.SizeBytes), maxBytes)
		v.number(at+".count", float64(row.Count), maxBytes)
		v.stat(at+".outOfPlace", row.OutOfPlace)
		v.stat(at+".inPlace", row.InPlace)
	}
}

func (v *validator) stat(at string, s NCCLStat) {
	v.number(at+".timeUs", s.TimeUS, maxTimeUS)
	v.number(at+".algBwGBps", s.AlgBW, maxBW)
	v.number(at+".busBwGBps", s.BusBW, maxBW)
}

// validator collects problems in document order.
type validator struct {
	problems []error
	more     int
}

func (v *validator) addf(field, format string, a ...any) {
	if len(v.problems) == maxReported {
		v.more++
		return
	}
	v.problems = append(v.problems, fmt.Errorf("%s: "+format, append([]any{field}, a...)...))
}

func (v *validator) err() error {
	if v.more > 0 {
		v.problems = append(v.problems, fmt.Errorf("and %d more", v.more))
	}
	return errors.Join(v.problems...)
}

// count reports whether n is within limit, recording a problem if not.
// Callers skip checking the parts of a list that is already too long.
func (v *validator) count(field string, n, limit int) bool {
	if n > limit {
		v.addf(field, "%d entries, at most %d are allowed", n, limit)
		return false
	}
	return true
}

// text checks a free-text field: valid UTF-8, at most limit bytes, and no
// control or format characters (those can hide or reorder text where it is
// shown); multiline fields may hold newlines and tabs.
func (v *validator) text(field, s string, limit int, multiline bool) {
	switch {
	case len(s) > limit:
		v.addf(field, "longer than %d bytes", limit)
	case !utf8.ValidString(s):
		v.addf(field, "not valid UTF-8")
	default:
		for _, r := range s {
			if multiline && (r == '\n' || r == '\t' || r == '\r') {
				continue
			}
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				v.addf(field, "contains control or format characters")
				return
			}
		}
	}
}

func (v *validator) version(field, s string) {
	if s != "" && !versionRE.MatchString(s) {
		v.addf(field, "must match %s", versionRE)
	}
}

func (v *validator) number(field string, x, limit float64) {
	if math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > limit {
		v.addf(field, "%g is out of range", x)
	}
}

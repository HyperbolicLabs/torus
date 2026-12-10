// Package share encodes a benchmark result into a URL fragment, so that a
// torus web UI can show it without the result ever reaching a server:
// browsers do not send the fragment (the part after '#') in requests.
//
// View links contain only display data. Private publishable links contain the
// full submission and use a separate fragment prefix.
//
// It is public so the hosted results service can import it. The API is
// pre-1.0 and may change between minor releases.
package share

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"time"

	"github.com/HyperbolicLabs/torus/pkg/cpuid"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// Version is the View format version, checked by the web UI.
const Version = 1

// MaxEncoded bounds the fragment the web UI accepts, in bytes.
const MaxEncoded = 64 << 10

// View is the shareable form of a result.
type View struct {
	V           int       `json:"v"`
	SKU         string    `json:"sku"`
	Product     string    `json:"product,omitempty"`
	GPUsPerNode int       `json:"gpusPerNode"`
	Nodes       int       `json:"nodes"`
	CPU         *CPU      `json:"cpu,omitempty"`
	MemoryBytes int64     `json:"memoryBytes,omitempty"`
	Driver      string    `json:"driver,omitempty"`
	CUDA        string    `json:"cuda,omitempty"`
	NCCL        string    `json:"nccl,omitempty"`
	NCCLTests   string    `json:"ncclTests,omitempty"`
	FinishedAt  time.Time `json:"finishedAt"`
	Runs        []Run     `json:"runs"`
}

// CPU is the host CPU as the result page shows it.
type CPU struct {
	Name      string `json:"name,omitempty"`
	Sockets   int    `json:"sockets,omitempty"`
	Cores     int    `json:"cores,omitempty"`
	Threads   int    `json:"threads,omitempty"`
	NUMANodes int    `json:"numaNodes,omitempty"`
}

// Run is one collective. Each row is [size bytes, time µs, algbw GB/s,
// busbw GB/s], out-of-place.
type Run struct {
	Op    string       `json:"op"`
	Scope string       `json:"scope"`
	Ranks int          `json:"ranks"`
	Rows  [][4]float64 `json:"rows"`
}

// FromSubmission keeps what the result page shows. CPU and memory are
// included only if the submission has them (--no-cpu, --no-memory).
func FromSubmission(s *v1alpha1.Submission) (*View, error) {
	if len(s.Hosts) == 0 || len(s.Hosts[0].GPUs) == 0 {
		return nil, errors.New("share: result has no GPUs")
	}
	h := s.Hosts[0]
	v := &View{
		V: Version, SKU: h.GPUs[0].SKU, Product: h.GPUs[0].Product,
		GPUsPerNode: len(h.GPUs), Nodes: len(s.Hosts),
		Driver: s.Env.Driver, CUDA: s.Env.CUDA, NCCL: s.Env.NCCLVersion, NCCLTests: s.Env.NCCLTestsVersion,
		FinishedAt: s.Metadata.FinishedAt.UTC().Truncate(time.Second),
	}
	if c := h.CPU; c != nil {
		v.CPU = &CPU{Name: cpuid.Name(c.Model, c.Vendor, c.Family, c.ModelID),
			Sockets: c.Sockets, Cores: c.Cores, Threads: c.Threads, NUMANodes: c.NUMANodes}
	}
	if m := h.Memory; m != nil {
		v.MemoryBytes = m.TotalBytes
	}
	for _, r := range s.Runs {
		run := Run{Op: r.Op, Scope: r.Scope, Ranks: r.Ranks}
		for _, row := range r.Rows {
			o := row.OutOfPlace
			run.Rows = append(run.Rows, [4]float64{float64(row.SizeBytes), o.TimeUS, o.AlgBW, o.BusBW})
		}
		v.Runs = append(v.Runs, run)
	}
	return v, nil
}

// Encode returns the fragment for v.
func Encode(v *View) (string, error) {
	return encode(v, 1<<20, MaxEncoded)
}

// ErrTooLarge means a result does not fit in a link.
var ErrTooLarge = errors.New("share: result too large for a link")

func encode(value any, maxRaw, maxEncoded int) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if len(raw) > maxRaw {
		return "", ErrTooLarge
	}
	var buf bytes.Buffer
	zw, _ := flate.NewWriter(&buf, flate.BestCompression) // valid level: no error
	if _, err := zw.Write(raw); err != nil {
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(buf.Bytes())
	if len(enc) > maxEncoded {
		return "", ErrTooLarge
	}
	return enc, nil
}

// Decode reverses Encode. The web UI does the same in the browser; this is
// for tests and tools.
func Decode(frag string) (*View, error) {
	if len(frag) > MaxEncoded {
		return nil, errors.New("share: fragment too large")
	}
	b, err := base64.RawURLEncoding.DecodeString(frag)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(b)), 1<<20))
	if err != nil {
		return nil, err
	}
	var v View
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	if v.V != Version {
		return nil, errors.New("share: unknown version")
	}
	return &v, nil
}

// URL is the view link for v on the torus site serving endpoint, which may
// be the submissions API URL or the site root.
func URL(endpoint string, v *View) (string, error) {
	frag, err := Encode(v)
	if err != nil {
		return "", err
	}
	return fragmentURL(endpoint, frag)
}

// PublishURL carries the original submission for explicit anonymous publication.
// Anyone with the link can read it. Use URL to share just the display data.
func PublishURL(endpoint string, sub *v1alpha1.Submission) (string, error) {
	frag, err := encode(sub, v1alpha1.DefaultLimits.MaxDocumentBytes, 1<<20)
	if err != nil {
		return "", err
	}
	return fragmentURL(endpoint, "submit."+frag)
}

func fragmentURL(endpoint, frag string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("share: endpoint must be an absolute URL")
	}
	return u.Scheme + "://" + u.Host + "/view#" + frag, nil
}

package v1alpha1

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1/schematest"
)

func golden(t *testing.T, name string) *Submission {
	t.Helper()
	b := schematest.Payload(name)
	var s Submission
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

func TestValidateGolden(t *testing.T) {
	for _, name := range []string{"h200-sxm-8gpu.json", "h200-sxm-2x8gpu.json"} {
		if err := golden(t, name).Validate(DefaultLimits); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Version fields take what real tools report.
func TestVersionsAccepted(t *testing.T) {
	for _, v := range []string{"2.32.3+cuda12.9", "2.21.1 (afd59ab)", "580.178.04", "13.0", "0.3.1",
		"0.0.0-dev", "dev", "v0.3.1-3-gabc1234-dirty", "12.4.1~rc2"} {
		s := golden(t, "h200-sxm-8gpu.json")
		s.Env.NCCLVersion, s.Metadata.ClientVersion = v, v
		if err := s.Validate(DefaultLimits); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestValidateRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(s *Submission)
		want string // the field the error names
	}{
		"apiVersion":    {func(s *Submission) { s.APIVersion = "x" }, "apiVersion: "},
		"no hosts":      {func(s *Submission) { s.Hosts = nil }, "hosts: "},
		"no GPUs":       {func(s *Submission) { s.Hosts[0].GPUs = nil }, "hosts[0].gpus: "},
		"no rows":       {func(s *Submission) { s.Runs = nil }, "runs: "},
		"link":          {func(s *Submission) { s.Env.Driver = "see https://x.example" }, "environment.driver: "},
		"huge busbw":    {func(s *Submission) { s.Runs[1].Rows[3].InPlace.BusBW = 1.7e308 }, "runs[1].rows[3].inPlace.busBwGBps: "},
		"control":       {func(s *Submission) { s.Env.OS = "Ubuntu\x1b[31m" }, "environment.os: "},
		"bidi override": {func(s *Submission) { s.Hosts[0].GPUs[2].Product = "NVIDIA \u202eH200" }, "hosts[0].gpus[2].product: "},
		"op":            {func(s *Submission) { s.Runs[0].Op = "<b>" }, "runs[0].op: "},
		"scope":         {func(s *Submission) { s.Runs[0].Scope = "rack" }, "runs[0].scope: "},
		"too many rows": {func(s *Submission) { s.Runs[0].Rows = make([]NCCLRow, DefaultLimits.MaxRowsPerRun+1) }, "runs[0].rows: "},
		"duration":      {func(s *Submission) { s.Runs[0].DurationSec = 1e9 }, "runs[0].durationSec: "},
		"long var name": {func(s *Submission) { s.Env.NCCLVariables = map[string]string{strings.Repeat("N", 200): "1"} }, "environment.ncclVariables: "},
		"long topology": {func(s *Submission) { s.Hosts[0].Topology = strings.Repeat("x", DefaultLimits.MaxTopology+1) }, "hosts[0].topology: "},
	} {
		s := golden(t, "h200-sxm-8gpu.json")
		tc.edit(s)
		err := s.Validate(DefaultLimits)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error naming %q", name, err, tc.want)
		}
	}
}

// Servers redact NCCL values they won't publish; a long value is not a
// reason to refuse a run.
func TestLongNCCLValueAccepted(t *testing.T) {
	s := golden(t, "h200-sxm-8gpu.json")
	s.Env.NCCLVariables = map[string]string{"NCCL_IB_HCA": strings.Repeat("mlx5_0:1,", 100)}
	if err := s.Validate(DefaultLimits); err != nil {
		t.Error(err)
	}
}

// Problems are reported in document order, the same every time, and capped.
func TestValidateErrorsDeterministicAndCapped(t *testing.T) {
	s := golden(t, "h200-sxm-8gpu.json")
	for i := range s.Runs {
		for j := range s.Runs[i].Rows {
			s.Runs[i].Rows[j].OutOfPlace.TimeUS = -2e12
		}
	}
	s.Env.Driver, s.Env.CUDA = "a/b", "c/d"
	first := s.Validate(DefaultLimits).Error()
	for range 20 {
		if got := s.Validate(DefaultLimits).Error(); got != first {
			t.Fatalf("error changed between runs:\n%s\n---\n%s", first, got)
		}
	}
	lines := strings.Split(first, "\n")
	if len(lines) != maxReported+1 || !strings.HasPrefix(lines[maxReported], "and ") {
		t.Errorf("want %d problems and a count of the rest, got:\n%s", maxReported, first)
	}
	if !strings.HasPrefix(lines[0], "environment.driver") || !strings.HasPrefix(lines[1], "environment.cuda") {
		t.Errorf("not in document order:\n%s", first)
	}
}

// The API reference states the default limits; keep it in step.
func TestDocsStateLimits(t *testing.T) {
	b, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Join(strings.Fields(string(b)), " ")
	for _, want := range []string{
		fmt.Sprintf("at most %d MiB", DefaultLimits.MaxDocumentBytes>>20),
		fmt.Sprintf("at most %d hosts, %d rows per run", DefaultLimits.MaxHosts, DefaultLimits.MaxRowsPerRun),
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("api/openapi.yaml doesn't say %q", want)
		}
	}
}

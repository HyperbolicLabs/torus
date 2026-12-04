package public

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HyperbolicLabs/torus/internal/store"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

const baseURL = "https://torus.example"

func golden(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/payloads/h200-sxm-8gpu.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// runs returns a decoded document's runs.
func runs(d map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range d["runs"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

// mutate decodes the golden payload, applies f and re-encodes it.
func mutate(t *testing.T, f func(doc map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(golden(t), &doc); err != nil {
		t.Fatal(err)
	}
	f(doc)
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type fixture struct {
	h   http.Handler
	mem *store.Memory
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{mem: store.NewMemory()}
	return f.with(t, f.mem)
}

// with serves the fixture's handler from st, which wraps f.mem or is it.
func (f *fixture) with(_ *testing.T, st store.Public) *fixture {
	f.now = time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC)
	f.h = New(st, Config{
		BaseURL: baseURL,
		Pepper:  []byte("test-pepper"),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:     func() time.Time { return f.now },
	})
	return f
}

func (f *fixture) do(method, path string, body []byte, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) submit(t *testing.T, body []byte, wantCode int) submitResponse {
	t.Helper()
	rec := f.do("POST", "/v1/submissions", body)
	if rec.Code != wantCode {
		t.Fatalf("POST /v1/submissions = %d, want %d: %s", rec.Code, wantCode, rec.Body)
	}
	var r submitResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSubmitListAndRender(t *testing.T) {
	f := newFixture(t)
	r := f.submit(t, golden(t), http.StatusCreated)
	if r.Status != store.StatusListed {
		t.Fatalf("status = %q, want listed", r.Status)
	}
	if len(r.ID) != 26 || strings.ToLower(r.ID) != r.ID {
		t.Errorf("id %q: want 26 lowercase base32 chars", r.ID)
	}
	if r.URL != baseURL+"/r/"+r.ID {
		t.Errorf("url = %q", r.URL)
	}
	if !strings.HasPrefix(r.ManageToken, "tmt_") || len(r.ManageToken) != 4+43 {
		t.Errorf("manageToken = %q", r.ManageToken)
	}

	// List.
	rec := f.do("GET", "/v1/results", nil)
	var list struct{ Items []ResultCard }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("list: %s", rec.Body)
	}
	it := list.Items[0]
	if it.SKU != "H200-SXM" || it.GPUsPerNode != 8 || it.Nodes != 1 || it.AllReducePeakBusBW != 479.62 || it.URL != r.URL {
		t.Errorf("item = %+v", it)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("CORS header = %q", got)
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "stale-while-revalidate") {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if rec := f.do("GET", "/v1/results?sku=B200-SXM", nil); !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("sku filter: %s", rec.Body)
	}
	if rec := f.do("GET", "/v1/skus", nil); !strings.Contains(rec.Body.String(), `{"sku":"H200-SXM","count":1}`) {
		t.Errorf("skus: %s", rec.Body)
	}

	// Detail: re-keyed, redacted.
	rec = f.do("GET", "/v1/results/"+r.ID, nil)
	var detail ResultDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || rec.Code != 200 {
		t.Fatalf("detail %d: %s", rec.Code, rec.Body)
	}
	h := detail.Submission.Hosts[0]
	if !strings.HasPrefix(h.Digest, "h_") || len(h.Digest) != 28 {
		t.Errorf("host digest = %q", h.Digest)
	}
	if !strings.HasPrefix(h.GPUs[0].Digest, "gpu_") || h.GPUs[0].Digest != h.Components[0].Digest {
		t.Errorf("gpu digest %q vs component %q", h.GPUs[0].Digest, h.Components[0].Digest)
	}
	stored := f.mem.Submissions()[0]
	if stored.HostDigest != h.Digest {
		t.Errorf("stored host digest %q != payload %q", stored.HostDigest, h.Digest)
	}
	if bytes.Contains(stored.Payload, []byte("sha256:")) {
		t.Error("stored payload contains a raw client digest")
	}
	if len(stored.Private.PrivateDigests) != 1+16 { // host + 8 GPUs + 8 NICs
		t.Errorf("private digests = %d", len(stored.Private.PrivateDigests))
	}
	vars := detail.Submission.Env.NCCLVariables
	if vars["NCCL_IB_HCA"] == redacted || vars["NCCL_SOCKET_IFNAME"] != redacted {
		t.Errorf("ncclVariables = %v", vars)
	}
	if rec := f.do("GET", "/v1/results/"+r.ID+"/raw", nil); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), stored.Payload) {
		t.Errorf("raw: %d", rec.Code)
	}

	// Pages.
	rec = f.do("GET", "/r/"+r.ID, nil)
	body := rec.Body.String()
	for _, want := range []string{"H200-SXM", "479.6", "all_gather", "No other public H200-SXM results with 8 GPUs × 1 node yet", "580.178.04"} {
		if !strings.Contains(body, want) {
			t.Errorf("result page missing %q", want)
		}
	}
	rec = f.do("GET", "/", nil)
	body = rec.Body.String()
	for _, want := range []string{"/r/" + r.ID, "H200-SXM", "<math", "install.sh | sh -s -- bench"} {
		if !strings.Contains(body, want) {
			t.Errorf("index missing %q", want)
		}
	}
	if rec := f.do("GET", "/?sku=B300-SXM", nil); strings.Contains(rec.Body.String(), "/r/"+r.ID) {
		t.Error("index sku filter did not filter")
	}
}

func TestPercentile(t *testing.T) {
	f := newFixture(t)
	first := f.submit(t, golden(t), http.StatusCreated)
	f.now = f.now.Add(time.Minute)
	// A slower second result on the same SKU.
	second := f.submit(t, scaleSpeed(t, "all_reduce", 0.5), http.StatusCreated)
	if body := f.do("GET", "/r/"+first.ID, nil).Body.String(); !strings.Contains(body, "at or above 100% of 1 other public H200-SXM result with 8 GPUs × 1 node") {
		t.Errorf("first: compare line missing:\n%s", body)
	}
	if body := f.do("GET", "/r/"+second.ID, nil).Body.String(); !strings.Contains(body, "at or above 0% of 1") {
		t.Error("second: compare line missing")
	}
}

// scaleSpeed makes op's runs k times faster and reprints them as
// nccl-tests would: a consistent result from a faster machine.
func scaleSpeed(t *testing.T, op string, k float64) []byte {
	s := loadPayload(t, "h200-sxm-8gpu.json")
	eachStat(s, func(r *v1alpha1.NCCLRun, size int64, st *v1alpha1.NCCLStat) {
		if r.Op == op {
			st.TimeUS /= k
			reprint(r.Op, r.Ranks, size, st)
		}
	})
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestQuarantineInflatedBusBW(t *testing.T) {
	f := newFixture(t)
	r := f.submit(t, scaleSpeed(t, "all_reduce", 2), http.StatusCreated)
	if r.Status != store.StatusQuarantined {
		t.Fatalf("status = %q, want quarantined", r.Status)
	}
	if rec := f.do("GET", "/v1/results", nil); !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("quarantined result listed: %s", rec.Body)
	}
	rec := f.do("GET", "/r/"+r.ID, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Unlisted") {
		t.Fatalf("result page %d", rec.Code)
	}
	for k, want := range map[string]string{"Cache-Control": "no-store", "X-Robots-Tag": "noindex", "Referrer-Policy": "no-referrer"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	fails := f.mem.Submissions()[0].Private.CheckFailures
	if len(fails) != 1 || !strings.Contains(fails[0], "exceeds 480 GB/s bound") {
		t.Errorf("check failures = %q", fails)
	}
}

// A one-GPU result is stored, reachable by link and explains itself, but
// stays off every public list.
func TestSubmitSingleGPUUnranked(t *testing.T) {
	f := newFixture(t)
	body, err := json.Marshal(singleGPU(t, "H200-PCIe"))
	if err != nil {
		t.Fatal(err)
	}
	r := f.submit(t, body, http.StatusCreated)
	if r.Status != store.StatusUnranked || !hasPrefix(r.Notes, "One GPU has no interconnect") {
		t.Fatalf("submit: status %q, notes %q", r.Status, r.Notes)
	}
	for _, path := range []string{"/v1/results", "/v1/skus", "/", "/results"} {
		if b := f.do("GET", path, nil).Body.String(); strings.Contains(b, r.ID) || strings.Contains(b, "H200-PCIe") {
			t.Errorf("%s lists the unranked result", path)
		}
	}
	rec := f.do("GET", "/r/"+r.ID, nil)
	if page := rec.Body.String(); rec.Code != 200 || !strings.Contains(page, "Unranked") || !strings.Contains(page, "One GPU has no interconnect to measure.") {
		t.Fatalf("result page %d:\n%s", rec.Code, page)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	var d ResultDetail
	if err := json.Unmarshal(f.do("GET", "/v1/results/"+r.ID, nil).Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Status != store.StatusUnranked || !hasPrefix(d.Notes, "One GPU") {
		t.Errorf("detail: status %q, notes %q", d.Status, d.Notes)
	}
	// Resubmitting the same document keeps its status and notes.
	if again := f.submit(t, body, http.StatusOK); again.ID != r.ID || again.Status != store.StatusUnranked || len(again.Notes) == 0 {
		t.Errorf("resubmit: %+v", again)
	}
}

// The real 2-node result lists, headlined by its fabric all_reduce.
func TestSubmitMultiNodeListed(t *testing.T) {
	f := newFixture(t)
	b, err := os.ReadFile("../../../testdata/payloads/h200-sxm-2x8gpu.json")
	if err != nil {
		t.Fatal(err)
	}
	r := f.submit(t, b, http.StatusCreated)
	if r.Status != store.StatusListed || len(r.Notes) > 0 {
		t.Fatalf("status %q, notes %q", r.Status, r.Notes)
	}
	if list := f.do("GET", "/v1/results", nil).Body.String(); !strings.Contains(list, r.ID) || !strings.Contains(list, `"nodes":2`) {
		t.Errorf("list: %s", list)
	}
}

func TestRejects(t *testing.T) {
	f := newFixture(t)
	for name, tc := range map[string]struct {
		body []byte
		code int
	}{
		"bad apiVersion": {mutate(t, func(d map[string]any) { d["apiVersion"] = "torus.hyperbolic.ai/v0" }), 400},
		"bad kind":       {mutate(t, func(d map[string]any) { d["kind"] = "Other" }), 400},
		"no hosts":       {mutate(t, func(d map[string]any) { d["hosts"] = []any{} }), 400},
		"no runs":        {mutate(t, func(d map[string]any) { d["runs"] = []any{} }), 400},
		"not json":       {[]byte("{"), 400},
		"bad label": {mutate(t, func(d map[string]any) {
			d["metadata"].(map[string]any)["labels"] = map[string]any{"rack": "a b"}
		}), 422},
		"provider label": {mutate(t, func(d map[string]any) {
			d["metadata"].(map[string]any)["labels"] = map[string]any{"provider": "acme"}
		}), 422},
		"too big": {bytes.Repeat([]byte(" "), maxSubmissionBytes+1), 413},
		"huge value": {mutate(t, func(d map[string]any) {
			runs(d)[0]["rows"].([]any)[0].(map[string]any)["outOfPlace"].(map[string]any)["busBwGBps"] = 1.7e308
		}), 400},
		"too many runs": {mutate(t, func(d map[string]any) {
			r := d["runs"].([]any)
			for len(r) <= v1alpha1.DefaultLimits.MaxRuns {
				r = append(r, r[0])
			}
			d["runs"] = r
		}), 400},
		"too many rows": {mutate(t, func(d map[string]any) {
			rows := runs(d)[0]["rows"].([]any)
			for len(rows) <= v1alpha1.DefaultLimits.MaxRowsPerRun {
				rows = append(rows, rows[0])
			}
			runs(d)[0]["rows"] = rows
		}), 400},
		"long driver": {mutate(t, func(d map[string]any) {
			d["environment"].(map[string]any)["driver"] = strings.Repeat("9", 65)
		}), 400},
		"link in a version": {mutate(t, func(d map[string]any) {
			d["environment"].(map[string]any)["ncclVersion"] = "see https://spam.example"
		}), 400},
		"control characters": {mutate(t, func(d map[string]any) {
			d["environment"].(map[string]any)["os"] = "Ubuntu\x1b[31m"
		}), 400},
		"bad op": {mutate(t, func(d map[string]any) { runs(d)[0]["op"] = "<script>" }), 400},
	} {
		rec := f.do("POST", "/v1/submissions", tc.body)
		if rec.Code != tc.code {
			t.Errorf("%s: code = %d, want %d: %s", name, rec.Code, tc.code, rec.Body)
		}
		if !strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("%s: body %s", name, rec.Body)
		}
	}
}

func TestDedupeAndDelete(t *testing.T) {
	f := newFixture(t)
	first := f.submit(t, golden(t), http.StatusCreated)
	if first.ManageToken == "" {
		t.Fatal("no manage token on create")
	}
	// Posting the same document again, as anyone holding a copy could,
	// finds the same result and grants nothing.
	again := f.submit(t, golden(t), http.StatusOK)
	if again.ID != first.ID || again.ManageToken != "" {
		t.Fatalf("dedupe: %+v vs %+v", again, first)
	}
	// The same document with different whitespace and an unknown field is
	// still the same document.
	var doc map[string]any
	if err := json.Unmarshal(golden(t), &doc); err != nil {
		t.Fatal(err)
	}
	doc["extra"] = map[string]any{"spam": "https://spam.example"}
	reformatted, _ := json.MarshalIndent(doc, "", "    ")
	if same := f.submit(t, reformatted, http.StatusOK); same.ID != first.ID || same.ManageToken != "" {
		t.Fatalf("reformatted copy: %+v", same)
	}
	path := "/v1/submissions/" + first.ID
	if rec := f.do("DELETE", path, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token = %d", rec.Code)
	}
	if rec := f.do("DELETE", path, nil, "Authorization", "Bearer "+newManageToken()); rec.Code != http.StatusForbidden {
		t.Errorf("wrong token = %d, want 403", rec.Code)
	}
	if rec := f.do("DELETE", path, nil, "Authorization", "Bearer "+first.ManageToken); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	for _, p := range []string{"/v1/results/" + first.ID, "/v1/results/" + first.ID + "/raw", "/r/" + first.ID} {
		if rec := f.do("GET", p, nil); rec.Code != http.StatusGone {
			t.Errorf("GET %s = %d, want 410", p, rec.Code)
		}
	}
	if rec := f.do("DELETE", path, nil, "Authorization", "Bearer "+first.ManageToken); rec.Code != http.StatusGone {
		t.Errorf("second delete = %d, want 410", rec.Code)
	}
	// A deleted document stays deleted.
	if rec := f.do("POST", "/v1/submissions", golden(t)); rec.Code != http.StatusGone {
		t.Errorf("re-POST after delete = %d, want 410: %s", rec.Code, rec.Body)
	}
	if rec := f.do("GET", "/v1/results/nope", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id = %d", rec.Code)
	}
}

func TestMiscRoutes(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/install.sh", nil)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "#!/bin/sh") || rec.Header().Get("Content-Type") != "text/x-shellscript; charset=utf-8" {
		t.Errorf("install.sh: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, p := range []string{"/healthz", "/readyz", "/static/style.css", "/static/copy.js"} {
		if rec := f.do("GET", p, nil); rec.Code != 200 {
			t.Errorf("GET %s = %d", p, rec.Code)
		}
	}
	if rec := f.do("POST", "/v1/results", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /v1/results = %d", rec.Code)
	}
	if rec := f.do("GET", "/nope", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /nope = %d", rec.Code)
	}
}

// The public listener must not serve admin routes or depend on the admin
// package.
func TestNoAdminSurface(t *testing.T) {
	f := newFixture(t)
	for _, m := range []string{"GET", "POST", "DELETE"} {
		for _, p := range []string{"/admin", "/admin/v1/submissions", "/admin/v1/submissions/x", "/admin/v1/submissions/x/status"} {
			if rec := f.do(m, p, nil); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d", m, p, rec.Code)
			}
		}
	}
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	if strings.Contains(string(out), "internal/server/admin") {
		t.Error("internal/server/public depends on internal/server/admin")
	}
}

func TestNCCLVariablePublic(t *testing.T) {
	for _, c := range []struct {
		name, value string
		want        bool
	}{
		{"NCCL_ALGO", "Ring", true},
		{"NCCL_IB_HCA", "mlx5_0:1,mlx5_1:1", true},
		{"NCCL_NCHANNELS_PER_NET_PEER", "8", true},
		{"NCCL_SOME_FUTURE_KNOB", "1", true},
		{"NCCL_SOCKET_IFNAME", "eth0", false},
		{"NCCL_IB_ADDR_FAMILY", "AF_INET6", false},
		{"NCCL_COMM_ID", "node-a:1234", false},
		{"NCCL_HOSTID", "abc", false},
		{"NCCL_TOPO_FILE", "topo.xml", false},
		{"NCCL_NET_PLUGIN", "/opt/plugins/libnccl-net.so", false},
		{"NCCL_NET_PLUGIN", "aws-ofi", true},
		{"NCCL_SOMETHING", "via 10.0.92.1", false},
		{"NCCL_SOMETHING", strings.Repeat("x", 257), false},
		{"FOO", "1", false},
	} {
		if got := ncclVariablePublic(c.name, c.value); got != c.want {
			t.Errorf("%s=%q: got %v, want %v", c.name, c.value, got, c.want)
		}
	}
}

func TestPublicListCap(t *testing.T) {
	f := newFixture(t)
	const n = publicListLimit + 3
	for i := range n {
		f.submit(t, mutate(t, func(doc map[string]any) {
			doc["metadata"].(map[string]any)["labels"] = map[string]any{"run": fmt.Sprint(i)}
		}), http.StatusCreated)
	}

	rec := f.do("GET", "/v1/results?limit=200", nil)
	var list struct {
		Items []json.RawMessage `json:"items"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != publicListLimit || list.Total != n {
		t.Errorf("items=%d total=%d, want %d of %d", len(list.Items), list.Total, publicListLimit, n)
	}

	page := f.do("GET", "/", nil).Body.String()
	if !strings.Contains(page, fmt.Sprintf("Showing %d of %d", publicListLimit, n)) || !strings.Contains(page, "Accounts coming soon") {
		t.Error("landing page should show the cap and the account call to action")
	}
}

func TestListFilters(t *testing.T) {
	f := newFixture(t)
	f.submit(t, golden(t), http.StatusCreated)
	for path, want := range map[string]int{
		"/v1/results?nodes=1":                      http.StatusOK,
		"/v1/results?sort=busbw&mem=256&cpu=x":     http.StatusOK,
		"/v1/results?sort=fastest":                 http.StatusBadRequest,
		"/v1/results?mem=-1":                       http.StatusBadRequest,
		"/results?sku=H200-SXM&nodes=1&sort=busbw": http.StatusOK,
		"/results?nodes=two":                       http.StatusBadRequest,
	} {
		if rec := f.do("GET", path, nil); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
	var list struct{ Total int }
	if err := json.Unmarshal(f.do("GET", "/v1/results?nodes=2", nil).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 0 {
		t.Errorf("nodes=2 matched %d single-node results", list.Total)
	}
}

func TestViewPage(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/view", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /view = %d", rec.Code)
	}
	for k, want := range map[string]string{"X-Robots-Tag": "noindex", "Referrer-Policy": "no-referrer"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if b := rec.Body.String(); !strings.Contains(b, "Not published or verified") || !strings.Contains(b, "/static/view.js") {
		t.Error("view page must carry the unverified banner and its script")
	}
}

func TestInstallPointsAtThisSite(t *testing.T) {
	for base, want := range map[string]string{
		"https://torus.staging.example":  "https://torus.staging.example",
		"":                               defaultSite,
		"https://evil.example/$(reboot)": defaultSite,
	} {
		script := string(installFor(siteURL(base)))
		if !strings.Contains(script, `site="${TORUS_SITE:-`+want+`}"`) {
			t.Errorf("base %q: install.sh does not default to %s", base, want)
		}
	}
	f := newFixture(t)
	if b := f.do("GET", "/install.sh", nil, "Host", "evil.example").Body.String(); strings.Contains(b, "evil.example") {
		t.Error("install.sh must not take its site from the Host header")
	}
}

func TestDocsPage(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/docs", nil, "Host", "evil.example")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /docs = %d", rec.Code)
	}
	b := rec.Body.String()
	for _, want := range []string{"curl -fsSL " + baseURL + "<wbr>/install.sh | sh -s -- bench --ui", `id="self-host"`, "/v1/results"} {
		if !strings.Contains(b, want) {
			t.Errorf("docs page lacks %q", want)
		}
	}
	if strings.Contains(b, "evil.example") {
		t.Error("docs commands must not take their site from the Host header")
	}
}

func TestVersionedAssets(t *testing.T) {
	f := newFixture(t)
	page := f.do("GET", "/docs", nil).Body.String()
	url, err := asset("style.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, `href="`+url+`"`) {
		t.Fatalf("page does not link %s", url)
	}
	if got := f.do("GET", url, nil).Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("versioned asset Cache-Control = %q, want immutable", got)
	}
	if got := f.do("GET", "/static/style.css?v=stale", nil).Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Errorf("stale version Cache-Control = %q, want the short cache", got)
	}
	if _, err := asset("missing.css"); err == nil {
		t.Error("an unknown asset must fail template rendering")
	}
}

func TestFavicon(t *testing.T) {
	f := newFixture(t)
	page := f.do("GET", "/", nil).Body.String()
	for _, tc := range []struct{ rel, name, ctype string }{
		{"icon", "favicon.svg", "image/svg+xml"},
		{"icon", "favicon-32.png", "image/png"},
		{"apple-touch-icon", "apple-touch-icon.png", "image/png"},
	} {
		url, err := asset(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(page, `<link rel="`+tc.rel+`" href="`+url+`"`) {
			t.Errorf("layout does not link %s as %s", url, tc.rel)
		}
		rec := f.do("GET", url, nil)
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), tc.ctype) {
			t.Errorf("GET %s = %d %q, want 200 %s", url, rec.Code, rec.Header().Get("Content-Type"), tc.ctype)
		}
		if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
			t.Errorf("%s Cache-Control = %q, want immutable", url, got)
		}
	}
	rec := f.do("GET", "/favicon.ico", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/x-icon" || rec.Body.Len() == 0 {
		t.Fatalf("GET /favicon.ico = %d %q (%d bytes)", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=86400" {
		t.Errorf("/favicon.ico Cache-Control = %q", got)
	}
}

// largestCluster is the two-node golden payload grown to v1alpha1.DefaultLimits.MaxHosts hosts,
// each with its baseline run: the biggest document torus should produce.
func largestCluster(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/payloads/h200-sxm-2x8gpu.json")
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	hosts, rs := d["hosts"].([]any), d["runs"].([]any)
	baseline := rs[0]
	for len(hosts) < v1alpha1.DefaultLimits.MaxHosts {
		hosts = append(hosts, hosts[0])
		rs = append(rs, baseline)
	}
	d["hosts"], d["runs"] = hosts, rs
	out, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The limits admit the largest cluster with room to spare, and one such
// submission costs a bounded amount of memory, which with
// submitBudget bounds what submissions can take from a replica.
func TestLargestClusterFits(t *testing.T) {
	body := largestCluster(t)
	if len(body) > int(float64(maxSubmissionBytes)*0.75) {
		t.Errorf("%d hosts take %d bytes, too close to the %d byte cap", v1alpha1.DefaultLimits.MaxHosts, len(body), maxSubmissionBytes)
	}
	f := newFixture(t)
	// Sent the way the CLI sends it: gzipped, and far smaller.
	zbuf := gzipBytes(t, body)
	t.Logf("%d hosts: %d KiB gzipped", v1alpha1.DefaultLimits.MaxHosts, zbuf.Len()>>10)
	if zbuf.Len() > len(body)/5 {
		t.Errorf("gzip only took %d KiB to %d KiB", len(body)>>10, zbuf.Len()>>10)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	rec := f.do("POST", "/v1/submissions", zbuf.Bytes(), "Content-Encoding", "gzip")
	runtime.ReadMemStats(&after)
	if rec.Code != http.StatusCreated {
		t.Fatalf("largest cluster = %d: %s", rec.Code, rec.Body)
	}
	alloc := after.TotalAlloc - before.TotalAlloc
	t.Logf("%d hosts: %d KiB body, %d MiB allocated", v1alpha1.DefaultLimits.MaxHosts, len(body)>>10, alloc>>20)
	if alloc > 256<<20 {
		t.Errorf("one submission allocated %d MiB", alloc>>20)
	}
	var r submitResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&before)
	page := f.do("GET", "/r/"+r.ID, nil)
	runtime.ReadMemStats(&after)
	t.Logf("its page: %d KiB, %d MiB allocated", page.Body.Len()>>10, (after.TotalAlloc-before.TotalAlloc)>>20)
	if page.Code != http.StatusOK || page.Body.Len() > 1<<20 {
		t.Errorf("page = %d, %d bytes", page.Code, page.Body.Len())
	}
}

// Fields the schema doesn't define are not stored or served, and NCCL
// variables are NCCL's only.
func TestStoredDocumentIsSchemaOnly(t *testing.T) {
	f := newFixture(t)
	r := f.submit(t, mutate(t, func(d map[string]any) {
		d["extra"] = map[string]any{"spam": "https://spam.example"}
		d["environment"].(map[string]any)["ncclVariables"] = map[string]any{
			"NCCL_ALGO": "Ring", "NCCL_SOCKET_IFNAME": "eth0", "HTTP_PROXY": "x"}
	}), http.StatusCreated)
	raw := f.do("GET", "/v1/results/"+r.ID+"/raw", nil).Body.String()
	for _, bad := range []string{"spam.example", "HTTP_PROXY", "eth0"} {
		if strings.Contains(raw, bad) {
			t.Errorf("stored document contains %q", bad)
		}
	}
	if !strings.Contains(raw, `"NCCL_ALGO":"Ring"`) {
		t.Error("NCCL_ALGO not kept")
	}
}

// blockingStore holds every Create until release is closed, counting
// those waiting.
type blockingStore struct {
	*store.Memory
	waiting *atomic.Int32
	release chan struct{}
}

func (b blockingStore) Create(ctx context.Context, s *store.NewSubmission) (string, string, bool, error) {
	b.waiting.Add(1)
	<-b.release
	return b.Memory.Create(ctx, s)
}

// Submissions share a byte budget while they are processed: one that
// doesn't fit beside those in flight is told to retry, and the budget is
// free again when they finish.
func TestSubmitBudget(t *testing.T) {
	st := blockingStore{store.NewMemory(), new(atomic.Int32), make(chan struct{})}
	waitFor := func(n int32) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); st.waiting.Load() < n; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d submissions reached the store, want %d", st.waiting.Load(), n)
			}
		}
	}
	f := (&fixture{mem: st.Memory}).with(t, st)
	big := largestCluster(t) // 3.3 MB of the 8 MiB budget
	small := golden(t)
	other := mutate(t, func(d map[string]any) { d["metadata"].(map[string]any)["clientVersion"] = "other" })
	held := make(chan int, 1)
	go func() { held <- f.do("POST", "/v1/submissions", big).Code }()
	waitFor(1)
	// The budget left takes an ordinary document but not one bigger than
	// what remains (padding is whitespace, so it is still the same JSON).
	huge := append(big[:len(big):len(big)], bytes.Repeat([]byte(" "), maxSubmissionBytes-len(big)-1)...)
	if rec := f.do("POST", "/v1/submissions", huge); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Errorf("second large = %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	smallDone := make(chan int, 1)
	go func() { smallDone <- f.do("POST", "/v1/submissions", small).Code }()
	waitFor(2) // both in flight at once
	close(st.release)
	if code := <-held; code != http.StatusCreated {
		t.Errorf("large = %d", code)
	}
	if code := <-smallDone; code != http.StatusCreated {
		t.Errorf("small beside large = %d", code)
	}
	if rec := f.do("POST", "/v1/submissions", other); rec.Code != http.StatusCreated {
		t.Errorf("after both finished = %d", rec.Code)
	}
}

func gzipBytes(t *testing.T, b []byte) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

// Dedupe is on the stored document. This pins its digest for the golden
// payload: if it changes, a schema or sanitize change has changed what is
// stored, and documents stored before it no longer dedupe against those
// stored after (nor do deleted ones stay deleted). Change the pin only on
// purpose, and say so in the release notes.
func TestStoredDigestPinned(t *testing.T) {
	f := newFixture(t)
	f.submit(t, golden(t), http.StatusCreated)
	const want = "sha256:faa27bb972deac9c6cd840d2be52af80ccdc55f8c1333e90a201ccd63c92e886"
	if got := f.mem.Submissions()[0].PayloadDigest; got != want {
		t.Errorf("stored digest of the golden payload = %s, pinned %s", got, want)
	}
}

// List totals stop at store.MaxPageTotal, and say when there are more.
func TestTotalsCapped(t *testing.T) {
	for _, tc := range []struct {
		n, total int
		more     bool
		text     string
	}{{3, 3, false, "3"}, {store.MaxPageTotal, store.MaxPageTotal, false, "10000"}, {store.MaxPageTotal + 1, store.MaxPageTotal, true, "10000+"}} {
		m := store.NewMemory()
		for i := range tc.n {
			s := &store.NewSubmission{PayloadDigest: fmt.Sprint(i)}
			s.ID, s.Status = fmt.Sprint(i), store.StatusListed
			if _, _, _, err := m.Create(context.Background(), s); err != nil {
				t.Fatal(err)
			}
		}
		pg, err := m.List(context.Background(), store.ListFilter{Limit: 10})
		if err != nil || pg.Total != tc.total || pg.More != tc.more || totalText(pg.Total, pg.More) != tc.text {
			t.Errorf("%d results: total %d, more %v, %q (%v)", tc.n, pg.Total, pg.More, totalText(pg.Total, pg.More), err)
		}
	}
}

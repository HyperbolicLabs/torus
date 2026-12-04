package submit

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1/schematest"
)

func TestSaveReceipt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "torus")
	for _, id := range []string{"a", "b"} {
		if _, err := SaveReceipt(dir, Receipt{ID: id, ManageToken: "tmt_x"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "receipts.jsonl")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	f, _ := os.Open(path)
	defer f.Close()
	var n int
	for sc := bufio.NewScanner(f); sc.Scan(); n++ {
		var r Receipt
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
	}
	if n != 2 {
		t.Errorf("receipts = %d, want 2", n)
	}
}

// Large documents are sent gzipped; small ones as they are, which every
// server accepts.
func TestPostCompressesLargeDocuments(t *testing.T) {
	for _, tc := range []struct {
		hosts int
		gzip  bool
	}{{1, false}, {128, true}} {
		var got string
		var decoded v1alpha1.Submission
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Get("Content-Encoding")
			var body io.Reader = r.Body
			if got == "gzip" {
				zr, err := gzip.NewReader(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				body = zr
			}
			if err := json.NewDecoder(body).Decode(&decoded); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":"x","url":"u","status":"listed"}`)
		}))
		sub := golden(t)
		for len(sub.Hosts) < tc.hosts {
			sub.Hosts = append(sub.Hosts, sub.Hosts[0])
			sub.Runs = append(sub.Runs, sub.Runs[0])
		}
		if _, err := Post(context.Background(), srv.URL, "", "test", sub); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		if (got == "gzip") != tc.gzip || len(decoded.Hosts) != tc.hosts {
			t.Errorf("%d hosts: Content-Encoding %q, decoded %d hosts", tc.hosts, got, len(decoded.Hosts))
		}
	}
}

// A result outside the limits is refused before anything is sent.
func TestPostValidatesFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("an invalid result reached the server")
	}))
	defer srv.Close()
	sub := golden(t)
	sub.Env.Driver = "see https://x.example"
	if _, err := Post(context.Background(), srv.URL, "", "test", sub); err == nil || !strings.Contains(err.Error(), "environment.driver") {
		t.Errorf("err = %v", err)
	}
}

func golden(t *testing.T) *v1alpha1.Submission {
	t.Helper()
	b := schematest.Payload("h200-sxm-8gpu.json")
	var s v1alpha1.Submission
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

// Reserved labels are refused before anything is sent.
func TestPostRefusesReservedLabels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a reserved label reached the server")
	}))
	defer srv.Close()
	sub := golden(t)
	sub.Metadata.Labels = map[string]string{"region": "us-east-1"}
	if _, err := Post(context.Background(), srv.URL, "", "test", sub); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("err = %v", err)
	}
}

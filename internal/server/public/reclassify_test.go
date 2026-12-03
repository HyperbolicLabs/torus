package public

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/HyperbolicLabs/torus/internal/store"
)

// storeStale stores the document as an older server would have: listed,
// with whatever summary that server computed, under rules version 0.
func storeStale(t *testing.T, mem *store.Memory, id string, doc []byte) {
	t.Helper()
	ns := &store.NewSubmission{
		Result: store.Result{
			Summary: store.Summary{ID: id, Status: store.StatusListed, SKU: "H200-PCIe", GPUsPerNode: 1, Nodes: 1, AllReducePeakBusBW: 1e6},
			Payload: doc,
		},
		PayloadDigest: "sha256:" + id,
		Private:       store.Private{ManageTokenHash: "x"},
	}
	if _, _, _, err := mem.Create(context.Background(), ns); err != nil {
		t.Fatal(err)
	}
}

func TestReclassify(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f := newFixture(t)
	one, err := json.Marshal(singleGPU(t, "H200-PCIe"))
	if err != nil {
		t.Fatal(err)
	}
	storeStale(t, f.mem, "stale1", one)
	storeStale(t, f.mem, "kept", one)
	// An operator listed "kept" on purpose; the rules must not undo that.
	if err := f.mem.SetStatus(ctx, "kept", store.StatusListed, "alice", "reviewed"); err != nil {
		t.Fatal(err)
	}
	current := f.submit(t, golden(t), http.StatusCreated)

	n, err := Reclassify(ctx, f.mem, log)
	if err != nil || n != 1 {
		t.Fatalf("Reclassify = %d, %v; want 1", n, err)
	}
	recs, _ := f.mem.AdminList(ctx, "", 0)
	got := map[string]store.AdminRecord{}
	for _, r := range recs {
		got[r.ID] = r
	}
	if r := got["stale1"]; r.Status != store.StatusUnranked || r.RulesVersion != rulesVersion ||
		r.AllReducePeakBusBW != 0 || !hasPrefix(r.Notes, "One GPU") {
		t.Errorf("stale1: %+v", r)
	}
	if r := got["kept"]; r.Status != store.StatusListed || r.RulesVersion != 0 {
		t.Errorf("operator decision overwritten: %+v", r)
	}
	if r := got[current.ID]; r.Status != store.StatusListed || r.RulesVersion != rulesVersion {
		t.Errorf("current submission: %+v", r)
	}
	pg, _ := f.mem.List(ctx, store.ListFilter{})
	for _, it := range pg.Items {
		if it.ID == "stale1" {
			t.Errorf("public list still has the reclassified result: %+v", pg)
		}
	}
	if pg.Total != 2 { // current, and kept by the operator
		t.Errorf("public list total %d", pg.Total)
	}
	var logged bool
	for _, a := range f.mem.Actions() {
		logged = logged || (a.Actor == store.ActorRules && a.SubmissionID == "stale1" && a.Action == "status:unranked")
	}
	if !logged {
		t.Errorf("status change not recorded: %+v", f.mem.Actions())
	}
	// A second pass finds nothing to do.
	if n, err := Reclassify(ctx, f.mem, log); err != nil || n != 0 {
		t.Errorf("second pass = %d, %v", n, err)
	}
}

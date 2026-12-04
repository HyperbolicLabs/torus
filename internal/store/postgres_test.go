package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// openTestPostgres opens TORUS_TEST_DATABASE_URL in a fresh schema that is
// dropped when the test ends.
func openTestPostgres(t *testing.T) *Postgres {
	raw := os.Getenv("TORUS_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TORUS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("torus_test_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Logf("drop test schema: %v", err)
		}
		admin.Close(context.Background())
	})
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	p, err := OpenPostgres(ctx, u.String(), PoolOptions{MaxConns: 4, StatementTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	// Migrating again is a no-op.
	if err := Migrate(ctx, p.pool); err != nil {
		t.Fatal(err)
	}
	return p
}

func sub(id, digest, status string, at time.Time, peak float64) *NewSubmission {
	return &NewSubmission{
		Result: Result{
			Summary: Summary{
				ID: id, ReceivedAt: at, Status: status, SKU: "H200-SXM", GPUsPerNode: 8, Nodes: 1,
				HostDigest: "h_x", NCCLVersion: "2.32.3", Driver: "580", AllReducePeakBusBW: peak,
			},
			Payload: []byte(`{"apiVersion":"torus.hyperbolic.ai/v1alpha1","runs":[]}`),
		},
		PayloadDigest: digest,
		Private: Private{
			ManageTokenHash: "tok-" + id,
			CheckFailures:   []string{"f1"},
			PrivateDigests:  map[string]string{"h_x": "abcd"},
		},
	}
}

func unranked(id, digest string, at time.Time) *NewSubmission {
	s := sub(id, digest, StatusUnranked, at, 0)
	s.SKU, s.GPUsPerNode = "H200-PCIe", 1
	s.Notes = []string{"One GPU has no interconnect to measure."}
	s.Private.CheckFailures = nil
	return s
}

func TestPostgres(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)

	for _, s := range []*NewSubmission{
		sub("a", "d1", StatusListed, t0, 400),
		sub("b", "d2", StatusListed, t0.Add(time.Minute), 470),
		sub("q", "d3", StatusQuarantined, t0.Add(2*time.Minute), 900),
		unranked("u", "d4", t0.Add(3*time.Minute)),
	} {
		if _, _, created, err := p.Create(ctx, s); err != nil || !created {
			t.Fatalf("create %s: created=%v err=%v", s.ID, created, err)
		}
	}
	// Same payload digest: existing id, and nothing changes: the first
	// manage token still rules.
	dup := sub("zzz", "d1", StatusListed, t0, 1)
	dup.Private.ManageTokenHash = "tok-new"
	id, status, created, err := p.Create(ctx, dup)
	if err != nil || created || id != "a" || status != StatusListed {
		t.Fatalf("dedupe: %s %s %v %v", id, status, created, err)
	}
	if err := p.DeleteByOwner(ctx, "a", "tok-new"); !errors.Is(err, ErrForbidden) {
		t.Errorf("repeat's token: %v", err)
	}

	pg, err := p.List(ctx, ListFilter{Limit: 10})
	list := pg.Items
	if err != nil || len(list) != 2 || pg.Total != 2 || list[0].ID != "b" || list[1].ID != "a" {
		t.Fatalf("list: %+v %v", pg, err)
	}
	if pg, _ := p.List(ctx, ListFilter{Limit: 1}); len(pg.Items) != 1 || pg.Total != 2 {
		t.Errorf("limit keeps total: %+v", pg)
	}
	if pg, _ := p.List(ctx, ListFilter{Nodes: 2, Limit: 10}); pg.Total != 0 {
		t.Errorf("nodes filter: %+v", pg)
	}
	if pg, _ := p.List(ctx, ListFilter{MinMemoryBytes: 1, Limit: 10}); pg.Total != 0 {
		t.Errorf("memory filter must exclude hidden memory: %+v", pg)
	}
	if list[0].AllReducePeakBusBW != 470 || list[0].CPUModel != "" || list[0].FabricDigest != "" {
		t.Errorf("summary: %+v", list[0])
	}
	if l, _ := p.List(ctx, ListFilter{SKU: "B200-SXM", Limit: 10}); len(l.Items) != 0 {
		t.Errorf("sku filter: %+v", l)
	}
	skus, err := p.SKUs(ctx)
	if err != nil || len(skus) != 1 || skus[0] != (SKUCount{"H200-SXM", 2}) {
		t.Errorf("skus: %+v %v", skus, err)
	}
	le, total, err := p.Rank(ctx, "H200-SXM", 8, 1, 470, "b")
	if err != nil || le != 1 || total != 1 {
		t.Errorf("rank: %d/%d %v", le, total, err)
	}
	if _, total, _ := p.Rank(ctx, "H200-SXM", 2, 1, 470, "x"); total != 0 {
		t.Errorf("rank mixes GPU counts: 2-GPU cohort has %d 8-GPU results", total)
	}

	u, err := p.Get(ctx, "u")
	if err != nil || u.Status != StatusUnranked || len(u.Notes) != 1 || u.Notes[0] != "One GPU has no interconnect to measure." {
		t.Fatalf("get unranked: %+v %v", u, err)
	}
	if l, _ := p.List(ctx, ListFilter{SKU: "H200-PCIe", Limit: 10}); l.Total != 0 {
		t.Errorf("unranked result listed: %+v", l)
	}

	r, err := p.Get(ctx, "q")
	if err != nil || r.Status != StatusQuarantined || string(r.Payload) == "" {
		t.Fatalf("get quarantined: %+v %v", r, err)
	}
	if _, err := p.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}

	// Admin reads include the private projection, never the token hash.
	ar, err := p.AdminGet(ctx, "a")
	if err != nil || ar.Private.ManageTokenHash != "" ||
		ar.Private.PrivateDigests["h_x"] != "abcd" || len(ar.Private.CheckFailures) != 1 || ar.PayloadDigest != "d1" {
		t.Fatalf("admin get: %+v %v", ar, err)
	}
	al, err := p.AdminList(ctx, StatusQuarantined, 10)
	if err != nil || len(al) != 1 || al[0].ID != "q" {
		t.Errorf("admin list: %+v %v", al, err)
	}

	if err := p.SetStatus(ctx, "b", StatusHidden, "alice", "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get(ctx, "b"); !errors.Is(err, ErrNotFound) {
		t.Errorf("hidden get: %v", err)
	}
	if err := p.SetStatus(ctx, "nope", StatusHidden, "alice", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("status of missing: %v", err)
	}

	if err := p.DeleteByOwner(ctx, "a", "tok-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get(ctx, "a"); !errors.Is(err, ErrGone) {
		t.Errorf("deleted get: %v", err)
	}
	if err := p.DeleteByOwner(ctx, "a", "tok-a"); !errors.Is(err, ErrGone) {
		t.Errorf("second delete: %v", err)
	}
	// The deleted document can't come back under a new id.
	if _, _, _, err := p.Create(ctx, sub("a2", "d1", StatusListed, t0, 1)); !errors.Is(err, ErrGone) {
		t.Errorf("re-create deleted document: %v", err)
	}
	if err := p.AdminDelete(ctx, "q", "alice", "abuse"); err != nil {
		t.Fatal(err)
	}
	var privRows, actions int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM submission_private`).Scan(&privRows); err != nil {
		t.Fatal(err)
	}
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM admin_actions WHERE actor = 'alice'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if privRows != 2 || actions != 2 { // b (hidden) and u (unranked) remain
		t.Errorf("private rows = %d (want 2), admin actions = %d (want 2)", privRows, actions)
	}
	if _, _, _, err := p.Create(ctx, sub("bad", "d9", "weird", t0, 0)); err == nil {
		t.Error("status CHECK constraint not enforced")
	}
}

func TestPostgresReclassify(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	for _, s := range []*NewSubmission{
		sub("old", "r1", StatusListed, t0, 900),
		sub("kept", "r2", StatusListed, t0, 900),
		sub("cur", "r3", StatusListed, t0, 470),
	} {
		if s.ID == "cur" {
			s.RulesVersion = 1
		}
		if _, _, _, err := p.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.SetStatus(ctx, "kept", StatusListed, "alice", "reviewed"); err != nil {
		t.Fatal(err)
	}
	stale, err := p.Stale(ctx, 1, "", 10)
	if err != nil || len(stale) != 1 || stale[0].ID != "old" || len(stale[0].Payload) == 0 {
		t.Fatalf("stale: %+v %v", stale, err)
	}
	if s, _ := p.Stale(ctx, 1, "old", 10); len(s) != 0 {
		t.Errorf("stale after old: %+v", s)
	}
	c := Classification{Status: StatusUnranked, SKU: "H200-PCIe", GPUsPerNode: 1, Nodes: 1,
		Notes: []string{"One GPU has no interconnect to measure."}, CheckFailures: []string{}, RulesVersion: 1}
	before, updated, err := p.Reclassify(ctx, "old", c)
	if err != nil || !updated || before != StatusListed {
		t.Fatalf("reclassify: %q %v %v", before, updated, err)
	}
	if _, updated, _ := p.Reclassify(ctx, "old", c); updated {
		t.Error("reclassified twice at one version")
	}
	if _, updated, _ := p.Reclassify(ctx, "kept", c); updated {
		t.Error("overwrote an operator's decision")
	}
	r, err := p.AdminGet(ctx, "old")
	if err != nil || r.Status != StatusUnranked || r.SKU != "H200-PCIe" || r.AllReducePeakBusBW != 0 ||
		len(r.Notes) != 1 || len(r.Private.CheckFailures) != 0 || r.RulesVersion != 1 {
		t.Errorf("after reclassify: %+v %v", r, err)
	}
	var rulesActions int
	if err := p.pool.QueryRow(ctx, `SELECT count(*) FROM admin_actions WHERE actor = $1 AND submission_id = 'old'
		AND action = 'status:unranked' AND reason = 'reclassified by rules v1 from listed'`,
		ActorRules).Scan(&rulesActions); err != nil || rulesActions != 1 {
		t.Errorf("rules actions = %d, %v", rulesActions, err)
	}
	// The rules' own action doesn't count as an operator's: a later
	// version can reclassify again.
	c.RulesVersion = 2
	if s, _ := p.Stale(ctx, 2, "", 10); len(s) != 2 {
		t.Errorf("stale at v2: %+v", s)
	}
	if _, updated, err := p.Reclassify(ctx, "old", c); err != nil || !updated {
		t.Errorf("v2 reclassify: %v %v", updated, err)
	}
}

// Memory filters past 2 GiB: the parameter is a bigint, not an int
// inferred from the literal it is compared with (2^31 bytes overflowed).
func TestPostgresMemoryFilter(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	big := sub("m", "dm", StatusListed, time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), 480)
	big.MemoryBytes = 2 << 40 // 2 TiB
	if _, _, _, err := p.Create(ctx, big); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		min  int64
		want int
	}{{1 << 30, 1}, {2 << 30, 1}, {512 << 30, 1}, {2 << 40, 1}, {3 << 40, 0}} {
		pg, err := p.List(ctx, ListFilter{MinMemoryBytes: tc.min, Limit: 10})
		if err != nil || pg.Total != tc.want {
			t.Errorf("memory ≥ %d: %d results, err %v; want %d", tc.min, pg.Total, err, tc.want)
		}
	}
}

// virtualized is stored, read back, and backfilled from the document for
// rows written before the column existed.
func TestPostgresVirtualized(t *testing.T) {
	p := openTestPostgres(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	vm := sub("v", "dv", StatusListed, t0, 480)
	vm.Virtualized = "kvm"
	old := sub("o", "do", StatusListed, t0.Add(time.Minute), 480)
	old.Payload = []byte(`{"apiVersion":"torus.hyperbolic.ai/v1alpha1","environment":{"virtualized":" None "},"runs":[]}`)
	for _, s := range []*NewSubmission{vm, old} {
		if _, _, _, err := p.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := p.Get(ctx, "v"); err != nil || r.Virtualized != "kvm" {
		t.Fatalf("stored virtualized: %q %v", r.Virtualized, err)
	}
	// "o" stands for a row from before 0005: no column value, only the document.
	migration, err := migrations.ReadFile("migrations/0005_virtualized.sql")
	if err != nil {
		t.Fatal(err)
	}
	backfill := string(migration[strings.Index(string(migration), "UPDATE"):])
	if _, err := p.pool.Exec(ctx, backfill); err != nil {
		t.Fatal(err)
	}
	pg, err := p.List(ctx, ListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range pg.Items {
		if s.ID == "o" && s.Virtualized != "none" {
			t.Errorf("backfilled virtualized = %q, want none (trimmed, lowercased)", s.Virtualized)
		}
	}
}

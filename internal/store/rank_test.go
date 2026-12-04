package store

import (
	"context"
	"testing"
	"time"
)

// Rank's cohort is SKU, GPUs per node and nodes: a 2-GPU H200 is not
// placed among 8-GPU H200s.
func TestMemoryRankCohort(t *testing.T) {
	m := NewMemory()
	ctx := context.Background()
	t0 := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	eight := sub("e", "de", StatusListed, t0, 480)
	two := sub("t", "dt", StatusListed, t0, 350)
	two.GPUsPerNode = 2
	for _, s := range []*NewSubmission{eight, two} {
		if _, _, _, err := m.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, total, _ := m.Rank(ctx, "H200-SXM", 2, 1, 350, "t"); total != 0 {
		t.Errorf("2-GPU cohort holds %d 8-GPU results", total)
	}
	if le, total, _ := m.Rank(ctx, "H200-SXM", 8, 1, 500, "x"); le != 1 || total != 1 {
		t.Errorf("8-GPU cohort: %d/%d, want 1/1", le, total)
	}
}

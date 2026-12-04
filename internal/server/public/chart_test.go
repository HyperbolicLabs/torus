package public

import (
	"fmt"
	"testing"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

func TestSizeCharts(t *testing.T) {
	row := func(size int64, bus, us float64) v1alpha1.NCCLRow {
		return v1alpha1.NCCLRow{SizeBytes: size, OutOfPlace: v1alpha1.NCCLStat{BusBW: bus, TimeUS: us}}
	}
	runs := []v1alpha1.NCCLRun{
		{Op: "all_gather", Scope: "fabric", Rows: []v1alpha1.NCCLRow{row(8, 0, 20), row(1<<20, 50, 40), row(8<<30, 320, 50000)}},
		{Op: "all_reduce", Scope: "fabric", Rows: []v1alpha1.NCCLRow{row(8, 0, 25), row(1<<20, 80, 30), row(8<<30, 480, 40000)}},
		{Op: "all_reduce", Scope: "host", Rows: []v1alpha1.NCCLRow{row(8, 0, 10), row(8<<30, 480, 30000)}},
	}
	cs := sizeCharts(runs, 2)
	if len(cs) != 2 {
		t.Fatalf("got %d charts, want busbw and latency", len(cs))
	}
	for _, c := range cs {
		if len(c.Series) != 2 || c.Series[0].Label != "all_reduce" || c.Series[0].Slot != 1 {
			t.Errorf("%s: fabric series in fixed op order expected, got %+v", c.ID, c.Series)
		}
		if c.XTicks[0].Label != "8 B" {
			t.Errorf("%s: size axis should start at 8 B, got %q", c.ID, c.XTicks[0].Label)
		}
		if len(c.Hits) != 3 {
			t.Errorf("%s: want a readout per size, got %d", c.ID, len(c.Hits))
		}
	}
	if top, step := niceScale(489.3); top != 500 || step != 100 {
		t.Errorf("niceScale(489.3) = %v, %v", top, step)
	}
}

// Charts stay bounded whatever the numbers: a value near the float limit
// once made the tick loop run forever.
func TestSizeChartsExtremeValues(t *testing.T) {
	for _, v := range []float64{1.7e308, 1e-300, 5e-324} {
		runs := []v1alpha1.NCCLRun{{Op: "all_reduce", Rows: []v1alpha1.NCCLRow{
			{SizeBytes: 8, OutOfPlace: v1alpha1.NCCLStat{BusBW: v, TimeUS: v}},
			{SizeBytes: 1 << 30, OutOfPlace: v1alpha1.NCCLStat{BusBW: 1, TimeUS: 1}},
		}}}
		for _, c := range sizeCharts(runs, 1) {
			if len(c.YTicks) > maxTicks+1 || len(c.XTicks) > maxTicks+1 {
				t.Errorf("%g: %s has %d y ticks, %d x ticks", v, c.ID, len(c.YTicks), len(c.XTicks))
			}
		}
	}
}

// A page draws and tabulates one run per collective, at most maxChartOps,
// however many runs the document holds.
func TestChartRunsBounded(t *testing.T) {
	var runs []v1alpha1.NCCLRun
	for i := range v1alpha1.DefaultLimits.MaxRuns {
		op := "all_reduce"
		if i%2 == 1 {
			op = fmt.Sprintf("op%d", i)
		}
		var rows []v1alpha1.NCCLRow
		for j := range v1alpha1.DefaultLimits.MaxRowsPerRun {
			rows = append(rows, v1alpha1.NCCLRow{SizeBytes: int64(i*v1alpha1.DefaultLimits.MaxRowsPerRun + j + 1), OutOfPlace: v1alpha1.NCCLStat{BusBW: 1, TimeUS: 1}})
		}
		runs = append(runs, v1alpha1.NCCLRun{Op: op, Rows: rows})
	}
	use := chartRuns(runs, 1, 1)
	if len(use) != maxChartOps || use[0].Op != "all_reduce" {
		t.Fatalf("chartRuns kept %d runs, first %q", len(use), use[0].Op)
	}
	for _, tb := range sizeTables(runs, 1) {
		if len(tb.Ops) != maxChartOps || len(tb.Rows) > maxChartOps*v1alpha1.DefaultLimits.MaxRowsPerRun {
			t.Errorf("%s: %d columns, %d rows", tb.Caption, len(tb.Ops), len(tb.Rows))
		}
	}
}

package nccl

import (
	"os"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	f, err := os.Open("testdata/all_reduce_8xh100.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	res, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(res.Rows), 3; got != want {
		t.Fatalf("rows = %d, want %d", got, want)
	}
	if res.AvgBusBW != 147.98 {
		t.Errorf("AvgBusBW = %v", res.AvgBusBW)
	}
	if res.NCCLVersion != "2.21.5+cuda12.4" {
		t.Errorf("NCCLVersion = %q", res.NCCLVersion)
	}
	if res.TestsVersion != "2.21.1 (afd59ab)" {
		t.Errorf("TestsVersion = %q", res.TestsVersion)
	}
	last := res.Rows[2]
	if last.SizeBytes != 8589934592 || last.InPlace.Wrong != -1 || last.OutOfPlace.BusBW != 401.72 {
		t.Errorf("last row = %+v", last)
	}
	if res.PeakBusBW() != 402.06 {
		t.Errorf("PeakBusBW = %v", res.PeakBusBW())
	}
}

func TestParseWithoutRootColumn(t *testing.T) {
	in := "  1024  256  float  sum  10.0  0.10  0.18  0  9.9  0.10  0.18  0\n"
	res, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows[0].Root != -1 || res.Rows[0].Count != 256 {
		t.Errorf("row = %+v", res.Rows[0])
	}
}

func TestParseEmpty(t *testing.T) {
	if _, err := Parse(strings.NewReader("# nothing\n")); err == nil {
		t.Fatal("expected error")
	}
}

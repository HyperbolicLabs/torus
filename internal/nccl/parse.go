// Package nccl runs NVIDIA nccl-tests binaries and parses their output.
package nccl

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// Result is the parsed output of one nccl-tests invocation.
type Result struct {
	Rows        []v1alpha1.NCCLRow
	AvgBusBW    float64
	WrongSum    int64
	NCCLVersion string
	// TestsVersion is what the binary reports, e.g. "2.21.1 (afd59ab)".
	TestsVersion string
}

// Parse reads the human-readable table nccl-tests writes to stdout. It is
// tolerant of the column layout differences between nccl-tests releases
// (with and without the "root" column).
func Parse(r io.Reader) (*Result, error) {
	res := &Result{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "# Avg bus bandwidth"):
			if v, ok := afterColon(line); ok {
				res.AvgBusBW, _ = strconv.ParseFloat(v, 64)
			}
		case strings.HasPrefix(line, "# Out of bounds values"):
			// "# Out of bounds values : 0 OK"
			if v, ok := afterColon(line); ok {
				f := strings.Fields(v)
				if len(f) > 0 {
					res.WrongSum, _ = strconv.ParseInt(f[0], 10, 64)
				}
			}
		case strings.HasPrefix(line, "# nccl-tests version "):
			// "# nccl-tests version 2.21.1 (afd59ab) nccl-headers=23203 ..."
			f := strings.Fields(strings.TrimPrefix(line, "# nccl-tests version "))
			if len(f) >= 2 && strings.HasPrefix(f[1], "(") {
				res.TestsVersion = f[0] + " " + f[1]
			} else if len(f) >= 1 {
				res.TestsVersion = f[0]
			}
		case strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "NCCL version") || strings.Contains(line, "NCCL INFO NCCL version"):
			// e.g. "hostname:123:123 [0] NCCL INFO NCCL version 2.21.5+cuda12.4"
			if i := strings.Index(line, "NCCL version"); i >= 0 {
				f := strings.Fields(line[i+len("NCCL version"):])
				if len(f) > 0 {
					res.NCCLVersion = f[0]
				}
			}
		default:
			row, ok := parseRow(line)
			if ok {
				res.Rows = append(res.Rows, row)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(res.Rows) == 0 {
		return nil, fmt.Errorf("nccl: no result rows found in output")
	}
	return res, nil
}

func afterColon(s string) (string, bool) {
	_, v, ok := strings.Cut(s, ":")
	return strings.TrimSpace(v), ok
}

// parseRow parses a data line. Two layouts exist:
//
//	size count type redop root  time algbw busbw wrong  time algbw busbw wrong   (13 fields)
//	size count type redop       time algbw busbw wrong  time algbw busbw wrong   (12 fields)
func parseRow(line string) (v1alpha1.NCCLRow, bool) {
	f := strings.Fields(line)
	var row v1alpha1.NCCLRow
	if len(f) != 12 && len(f) != 13 {
		return row, false
	}
	size, err1 := strconv.ParseInt(f[0], 10, 64)
	count, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		return row, false
	}
	row.SizeBytes, row.Count, row.Type, row.RedOp = size, count, f[2], f[3]
	rest := f[4:]
	row.Root = -1
	if len(f) == 13 {
		row.Root, _ = strconv.Atoi(f[4])
		rest = f[5:]
	}
	var ok bool
	if row.OutOfPlace, ok = parseStat(rest[0:4]); !ok {
		return row, false
	}
	if row.InPlace, ok = parseStat(rest[4:8]); !ok {
		return row, false
	}
	return row, true
}

func parseStat(f []string) (v1alpha1.NCCLStat, bool) {
	var s v1alpha1.NCCLStat
	var err error
	if s.TimeUS, err = strconv.ParseFloat(f[0], 64); err != nil {
		return s, false
	}
	if s.AlgBW, err = strconv.ParseFloat(f[1], 64); err != nil {
		return s, false
	}
	if s.BusBW, err = strconv.ParseFloat(f[2], 64); err != nil {
		return s, false
	}
	if f[3] == "N/A" {
		s.Wrong = -1
	} else if s.Wrong, err = strconv.ParseInt(f[3], 10, 64); err != nil {
		return s, false
	}
	return s, true
}

// PeakBusBW returns the highest out-of-place bus bandwidth across rows.
func (r *Result) PeakBusBW() float64 {
	var peak float64
	for _, row := range r.Rows {
		peak = max(peak, row.OutOfPlace.BusBW, row.InPlace.BusBW)
	}
	return peak
}

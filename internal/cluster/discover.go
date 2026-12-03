// Package cluster decides which hosts a benchmark spans and runs commands on
// them over SSH.
//
// torus never scans the network for peers. A multi-node run happens only when
// the user names the hosts or a scheduler has already allocated them.
package cluster

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Source says how the host list was determined.
type Source string

// Discovery sources, in no particular order.
const (
	SourceSingle   Source = "single"
	SourceFlag     Source = "flag"
	SourceHostfile Source = "hostfile"
	SourceSlurm    Source = "slurm"
	SourceMPI      Source = "mpi-hostfile"
)

// Plan is the set of hosts a run spans. Hosts[0] is the local host when the
// run is single-node; for multi-node runs the local host need not be listed.
type Plan struct {
	Hosts  []string
	Source Source
}

// MultiNode reports whether the plan spans more than one host.
func (p Plan) MultiNode() bool { return len(p.Hosts) > 1 }

// Options are the user's explicit choices.
type Options struct {
	Hosts      []string // --hosts
	Hostfile   string   // --hostfile
	SingleNode bool     // --single-node
}

// mpiHostfiles are well-known hostfile locations written by launchers such as
// the Kubeflow MPI operator.
var mpiHostfiles = []string{"/etc/mpi/hostfile"}

// Discover returns the plan, in order of precedence: explicit flags, then a
// SLURM allocation, then an MPI hostfile, then the local host alone.
func Discover(ctx context.Context, o Options, getenv func(string) string) (Plan, error) {
	switch {
	case o.SingleNode:
		return Plan{Source: SourceSingle}, nil
	case len(o.Hosts) > 0:
		return Plan{Hosts: dedupe(o.Hosts), Source: SourceFlag}, nil
	case o.Hostfile != "":
		h, err := readHostfile(o.Hostfile)
		return Plan{Hosts: h, Source: SourceHostfile}, err
	}
	if nl := getenv("SLURM_JOB_NODELIST"); nl != "" {
		h, err := slurmHosts(ctx, nl)
		if err != nil {
			return Plan{}, err
		}
		return Plan{Hosts: h, Source: SourceSlurm}, nil
	}
	files := mpiHostfiles
	if f := getenv("OMPI_MCA_orte_default_hostfile"); f != "" {
		files = append([]string{f}, files...)
	}
	for _, f := range files {
		if h, err := readHostfile(f); err == nil && len(h) > 0 {
			return Plan{Hosts: h, Source: SourceMPI}, nil
		}
	}
	return Plan{Source: SourceSingle}, nil
}

func slurmHosts(ctx context.Context, nodelist string) ([]string, error) {
	out, err := exec.CommandContext(ctx, "scontrol", "show", "hostnames", nodelist).Output()
	if err != nil {
		return nil, fmt.Errorf("expand SLURM_JOB_NODELIST %q: %w", nodelist, err)
	}
	return dedupe(strings.Fields(string(out))), nil
}

// readHostfile parses OpenMPI-style hostfiles: one host per line, optional
// "slots=N" and comments.
func readHostfile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var hosts []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if fields := strings.Fields(line); len(fields) > 0 {
			hosts = append(hosts, fields[0])
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("hostfile %s lists no hosts", path)
	}
	return dedupe(hosts), nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range in {
		h = strings.TrimSpace(h)
		if h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

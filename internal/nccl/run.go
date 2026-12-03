package nccl

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// TestsRef is the nccl-tests release torus builds and reports by default.
// Pinning one version keeps results comparable across submissions.
const TestsRef = "v2.22.0"

const testsRepo = "https://github.com/NVIDIA/nccl-tests.git"

// Ops are the collectives torus runs by default.
var Ops = []string{"all_reduce", "all_gather", "reduce_scatter", "alltoall", "sendrecv"}

// Config describes a run. How it is launched follows from the build and
// the hosts; see Config.command.
type Config struct {
	Build    Build // nccl-tests to run; its directory is the same on every host
	GPUs     int   // GPUs per host
	Hosts    []string
	RshArgs  string // OpenMPI plm_rsh_args; same ssh settings torus uses
	MinBytes string
	MaxBytes string
	Iters    int
	// Warmup is nccl-tests' -w: untimed iterations before each message
	// size is timed. Nil picks a default from Iters and the hosts; see
	// DefaultWarmup.
	Warmup *int
	Stdout io.Writer // optional tee of raw output
}

// DefaultWarmup is the -w a run uses unless told otherwise: a quarter of
// the timed iterations on one host, half across hosts, and at least one.
//
// nccl-tests' own default is one iteration per size. NCCL connects peers
// lazily, per algorithm and protocol, and across hosts that means network
// connections set up on first use; with many ranks, the first iterations
// also absorb ranks arriving out of step. More warm-up lets every rank
// settle before timing starts. nccl-tests warms up before both the
// out-of-place and in-place measurement of every size, so the cost is the
// same fraction of the timed work: a quarter more on one host, half more
// across hosts (5 and 10 at the default 20 iterations).
func DefaultWarmup(iters, hosts int) int {
	if hosts > 1 {
		return max(1, iters/2)
	}
	return max(1, iters/4)
}

// warmup is the -w a run uses.
func (c Config) warmup() int {
	if c.Warmup != nil {
		return *c.Warmup
	}
	return DefaultWarmup(c.Iters, len(c.Hosts))
}

// Source records where the nccl-tests binaries came from. Results from the
// pinned build are directly comparable; others are labelled as such.
type Source string

// Sources of nccl-tests binaries.
const (
	SourcePinned Source = "pinned" // TestsRef, built by torus
	SourcePath   Source = "path"   // found on $PATH
	SourceCustom Source = "custom" // --nccl-tests-dir
)

func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}

func runCmd(ctx context.Context, dir, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v: %w\n%s", name, args, err, tail(buf.Bytes(), 2000))
	}
	return nil
}

func tail(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}

// Run executes one collective and returns the parsed run.
func Run(ctx context.Context, c Config, op string) (*v1alpha1.NCCLRun, error) {
	name, args, err := c.command(op, os.Environ(), os.Geteuid() == 0)
	if err != nil {
		return nil, err
	}
	nodes := max(len(c.Hosts), 1)
	scope := v1alpha1.ScopeHost
	if nodes > 1 {
		scope = v1alpha1.ScopeFabric
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "NCCL_DEBUG=VERSION")
	var out bytes.Buffer
	w := io.Writer(&out)
	if c.Stdout != nil {
		w = io.MultiWriter(&out, c.Stdout)
	}
	cmd.Stdout, cmd.Stderr = w, w
	start := time.Now()
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s_perf: %w\n%s", op, err, tail(out.Bytes(), 2000))
	}
	res, err := Parse(&out)
	if err != nil {
		return nil, fmt.Errorf("%s_perf: %w", op, err)
	}
	return &v1alpha1.NCCLRun{
		Op:           op,
		Scope:        scope,
		Args:         c.testArgs(),
		Ranks:        c.GPUs * nodes,
		Nodes:        nodes,
		Rows:         res.Rows,
		AvgBusBW:     res.AvgBusBW,
		PeakBusBW:    res.PeakBusBW(),
		WrongTotal:   res.WrongSum,
		DurationSec:  time.Since(start).Seconds(),
		NCCLVersion:  res.NCCLVersion,
		TestsVersion: res.TestsVersion,
	}, nil
}

// testArgs are the nccl-tests arguments, recorded with each run.
func (c Config) testArgs() []string {
	perProc := c.GPUs
	if len(c.Hosts) > 1 {
		perProc = 1
	}
	return []string{"-b", c.MinBytes, "-e", c.MaxBytes, "-f", "2", "-g", fmt.Sprint(perProc),
		"-w", fmt.Sprint(c.warmup()), "-n", fmt.Sprint(c.Iters), "-c", "1"}
}

// command is how op is launched, which follows from the build:
//   - across hosts: mpirun, one rank per GPU (an MPI build is required);
//   - one host, MPI build: mpirun starting a single process that drives
//     every GPU, as an MPI binary cannot initialize without a launcher;
//   - one host, plain build: that process, run directly.
//
// Both single-host forms measure the same thing: one process, -g GPUs.
func (c Config) command(op string, environ []string, root bool) (string, []string, error) {
	bin := filepath.Join(c.Build.Dir, op+"_perf")
	run := append([]string{bin}, c.testArgs()...)
	switch {
	case len(c.Hosts) > 1 && !c.Build.MPI:
		return "", nil, fmt.Errorf("nccl-tests in %s is built without MPI and cannot run across hosts", c.Build.Dir)
	case len(c.Hosts) > 1:
		return "mpirun", append(MPIArgs(c.Hosts, c.GPUs, c.RshArgs, environ, root), run...), nil
	case c.Build.MPI:
		return "mpirun", append(localMPIArgs(root), run...), nil
	}
	return run[0], run[1:], nil
}

// localMPIArgs start one process on this host.
//   - Binding is off: the single process runs a proxy thread per GPU, and
//     mpirun's default would pin all of them to one core.
//   - Open MPI's own messaging stays on loopback. The launch never leaves
//     the host, and cluster settings such as OMPI_MCA_oob_tcp_if_include
//     naming a fabric interface would otherwise stop it from starting where
//     that interface is absent. NCCL's settings are left alone.
func localMPIArgs(root bool) []string {
	args := []string{"-np", "1", "--bind-to", "none",
		"--mca", "oob_tcp_if_include", "127.0.0.0/8", "--mca", "btl_tcp_if_include", "127.0.0.0/8"}
	if root {
		args = append(args, "--allow-run-as-root")
	}
	return args
}

// MPIArgs builds OpenMPI arguments that place one rank per GPU on each host
// and forward the NCCL and CUDA environment to remote ranks.
func MPIArgs(hosts []string, gpusPerHost int, rshArgs string, environ []string, root bool) []string {
	hostSlots := make([]string, len(hosts))
	for i, h := range hosts {
		hostSlots[i] = fmt.Sprintf("%s:%d", h, gpusPerHost)
	}
	args := []string{
		"-np", fmt.Sprint(len(hosts) * gpusPerHost),
		"-H", strings.Join(hostSlots, ","),
		"--map-by", fmt.Sprintf("ppr:%d:node", gpusPerHost),
		"--bind-to", "none",
	}
	if rshArgs != "" {
		args = append(args, "--mca", "plm_rsh_args", rshArgs)
	}
	if root {
		args = append(args, "--allow-run-as-root")
	}
	args = append(args, "-x", "NCCL_DEBUG=VERSION", "-x", "PATH", "-x", "LD_LIBRARY_PATH")
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "NCCL_") && k != "NCCL_DEBUG" || strings.HasPrefix(k, "UCX_") || k == "CUDA_HOME" {
			args = append(args, "-x", k)
		}
	}
	return args
}

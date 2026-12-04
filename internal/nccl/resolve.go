package nccl

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// EnvTestsDir names the environment variable that points torus at a
// directory of nccl-tests binaries, like --nccl-tests-dir.
const EnvTestsDir = "TORUS_NCCL_TESTS_DIR"

// Build is a directory of nccl-tests binaries and what torus learned about
// them by inspecting all_reduce_perf.
type Build struct {
	Dir    string
	Source Source
	// Suffix is the build's NAME_SUFFIX: "" for all_reduce_perf, "_mpi"
	// for all_reduce_perf_mpi, as NVIDIA's containers ship the MPI build.
	Suffix string
	// MPI is true when the binaries link libmpi (built with MPI=1). Such
	// binaries must be started by mpirun, even on one host; others run as
	// a single process driving every GPU and cannot span hosts.
	MPI bool
}

// Binary is the path of op's test binary, e.g. Binary("all_reduce").
func (b Build) Binary(op string) string {
	return filepath.Join(b.Dir, op+"_perf"+b.Suffix)
}

// suffixes are the NAME_SUFFIXes torus recognizes, in order of preference:
// nccl-tests' default, then the one NVIDIA's NGC containers use for the
// MPI build (make MPI=1 NAME_SUFFIX=_mpi).
var suffixes = []string{"", "_mpi"}

// ResolveOptions says what the run needs from nccl-tests.
type ResolveOptions struct {
	Dir string // --nccl-tests-dir; used as given, or the run fails
	// NeedMPI is set for runs across hosts: only an MPI build can bootstrap
	// ranks on more than one node.
	NeedMPI bool
	Log     io.Writer
}

// Resolve finds the nccl-tests build for a run. torus never fetches or
// builds nccl-tests: it uses the binaries the host already has, and which
// version they are is the user's choice, recorded with the result.
//
// A directory named by --nccl-tests-dir or $TORUS_NCCL_TESTS_DIR is used as
// given, or the run fails. Otherwise all_reduce_perf (or
// all_reduce_perf_mpi) on $PATH, then the
// places nccl-tests is commonly built (knownDirs). Each candidate is
// inspected, not assumed: one that cannot serve the run is skipped with its
// reason, and if none can, the error says where torus looked and how to
// build nccl-tests.
func Resolve(o ResolveOptions) (Build, error) {
	return resolver{
		ResolveOptions: o,
		getenv:         os.Getenv,
		lookPath:       exec.LookPath,
		homeDir:        os.UserHomeDir,
		inspect:        inspect,
	}.resolve()
}

// resolver holds Resolve's selection logic, apart from the environment and
// the filesystem, so tests can drive it.
type resolver struct {
	ResolveOptions
	getenv   func(string) string
	lookPath func(file string) (string, error)
	homeDir  func() (string, error)
	// inspect reports whether the binary at path is usable and whether it
	// links MPI; an error wrapping os.ErrNotExist when there is none.
	inspect func(path string) (mpi bool, err error)
}

// knownDirs are where nccl-tests is commonly built or installed: the
// nccl-tests Makefile's default build/ under the usual checkout locations.
// "~" is the user's home directory.
var knownDirs = []string{
	"/usr/local/nccl-tests/build",
	"/usr/local/nccl-tests",
	"/opt/nccl-tests/build",
	"/opt/nccl-tests",
	"~/nccl-tests/build",
}

func (r resolver) resolve() (Build, error) {
	if r.Log == nil {
		r.Log = io.Discard
	}
	if r.Dir != "" {
		b, err := r.candidate(r.Dir, SourceCustom)
		if err != nil {
			return Build{}, fmt.Errorf("--nccl-tests-dir %s: %w", r.Dir, err)
		}
		return b, nil
	}
	if d := r.getenv(EnvTestsDir); d != "" {
		b, err := r.candidate(d, SourceEnv)
		if err != nil {
			return Build{}, fmt.Errorf("%s=%s: %w", EnvTestsDir, d, err)
		}
		return b, nil
	}

	var looked, skipped []string
	var pathDirs []string
	for _, sfx := range suffixes {
		if p, err := r.lookPath("all_reduce_perf" + sfx); err == nil && !slices.Contains(pathDirs, filepath.Dir(p)) {
			pathDirs = append(pathDirs, filepath.Dir(p))
		}
	}
	if len(pathDirs) == 0 {
		looked = append(looked, "$PATH")
	}
	for _, dir := range pathDirs {
		b, err := r.candidate(dir, SourcePath)
		if err == nil {
			fmt.Fprintf(r.Log, "using nccl-tests from %s (on $PATH)\n", dir)
			return b, nil
		}
		skipped = append(skipped, dir+": "+err.Error())
	}
	for _, d := range knownDirs {
		dir := r.expand(d)
		if dir == "" {
			continue
		}
		b, err := r.candidate(dir, SourceDiscovered)
		if err == nil {
			fmt.Fprintf(r.Log, "using nccl-tests from %s\n", dir)
			return b, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			looked = append(looked, d)
		} else {
			skipped = append(skipped, dir+": "+err.Error())
		}
	}
	return Build{}, r.notFound(looked, skipped)
}

// candidate inspects dir's builds, one per known suffix, and returns the
// first that can serve the run. Its error wraps os.ErrNotExist only when
// dir holds no all_reduce_perf of any suffix.
func (r resolver) candidate(dir string, src Source) (Build, error) {
	var first error
	for _, sfx := range suffixes {
		mpi, err := r.inspect(filepath.Join(dir, "all_reduce_perf"+sfx))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil && r.NeedMPI && !mpi {
			err = errors.New("built without MPI, which a run across hosts needs (rebuild nccl-tests with MPI=1)")
		}
		if err == nil {
			return Build{Dir: dir, Source: src, Suffix: sfx, MPI: mpi}, nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = fmt.Errorf("no all_reduce_perf in %s: %w", dir, os.ErrNotExist)
	}
	return Build{}, first
}

// expand resolves a leading "~/" to the home directory; "" if there is none.
func (r resolver) expand(dir string) string {
	rest, ok := strings.CutPrefix(dir, "~/")
	if !ok {
		return dir
	}
	home, err := r.homeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, rest)
}

// notFound explains where torus looked, what it skipped and why, and how
// to get nccl-tests.
func (r resolver) notFound(looked, skipped []string) error {
	var b strings.Builder
	b.WriteString("nccl-tests not found")
	if len(looked) > 0 {
		fmt.Fprintf(&b, " (looked in %s)", strings.Join(looked, ", "))
	}
	for _, s := range skipped {
		b.WriteString("\n  skipped " + s)
	}
	b.WriteString("\n\nBuild it (needs CUDA and NCCL's development package, e.g. libnccl-dev):\n")
	if r.NeedMPI {
		b.WriteString("  git clone https://github.com/NVIDIA/nccl-tests && make -C nccl-tests -j MPI=1 MPI_HOME=<your MPI prefix>\n")
	} else {
		b.WriteString("  git clone https://github.com/NVIDIA/nccl-tests && make -C nccl-tests -j\n")
	}
	b.WriteString("then pass --nccl-tests-dir ./nccl-tests/build or set " + EnvTestsDir + ".")
	if r.NeedMPI {
		b.WriteString("\nA run across hosts needs the MPI build at the same path on every host.")
	}
	return errors.New(b.String())
}

// inspect reports whether the nccl-tests binary at path links libmpi,
// reading its ELF dynamic section rather than running it. It returns an
// error wrapping os.ErrNotExist when there is no such file.
func inspect(path string) (bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return false, fmt.Errorf("no %s: %w", path, os.ErrNotExist)
	}
	if fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
		return false, fmt.Errorf("%s is not executable", path)
	}
	f, err := elf.Open(path)
	if err != nil {
		return false, fmt.Errorf("%s: not an ELF binary: %w", path, err)
	}
	defer f.Close()
	libs, err := f.ImportedLibraries()
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return linksMPI(libs), nil
}

// linksMPI reports whether a binary needing libs uses MPI. Every MPI
// implementation nccl-tests builds against (Open MPI, MPICH, Intel MPI,
// MVAPICH, HPC-X) ships its C library as libmpi.so.N.
func linksMPI(libs []string) bool {
	for _, l := range libs {
		if strings.HasPrefix(l, "libmpi.so") {
			return true
		}
	}
	return false
}

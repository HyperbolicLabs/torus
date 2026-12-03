package nccl

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Build is a directory of nccl-tests binaries and what torus learned about
// them by inspecting all_reduce_perf.
type Build struct {
	Dir    string
	Source Source
	// MPI is true when the binaries link libmpi (built with MPI=1). Such
	// binaries must be started by mpirun, even on one host; others run as
	// a single process driving every GPU and cannot span hosts.
	MPI bool
}

// ResolveOptions says what the run needs from nccl-tests.
type ResolveOptions struct {
	Dir      string // --nccl-tests-dir; used as given, or the run fails
	CacheDir string // where the pinned build lives
	// NeedMPI is set for runs across hosts: only an MPI build can bootstrap
	// ranks on more than one node.
	NeedMPI bool
	Log     io.Writer
}

// Resolve picks the nccl-tests build for a run. An explicit directory is
// used as given. Otherwise it prefers the pinned release, built by torus
// with or without MPI as the run needs, and falls back to nccl-tests on
// $PATH. Each candidate is inspected, not assumed: one that cannot serve
// the run is skipped with its reason, and if none can, the error lists
// every reason.
func Resolve(ctx context.Context, o ResolveOptions) (Build, error) {
	return resolver{
		ResolveOptions: o,
		lookPath:       exec.LookPath,
		inspect:        inspect,
		buildPinned: func(mpi bool) (string, error) {
			return buildPinned(ctx, o.CacheDir, mpi, o.Log)
		},
	}.resolve()
}

// resolver holds Resolve's selection logic, apart from the filesystem and
// the compiler, so tests can drive it.
type resolver struct {
	ResolveOptions
	lookPath    func(file string) (string, error)
	inspect     func(dir string) (mpi bool, err error)
	buildPinned func(mpi bool) (dir string, err error)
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
	var skipped []string
	dir, err := r.buildPinned(r.NeedMPI)
	if err == nil {
		b, cerr := r.candidate(dir, SourcePinned)
		if cerr == nil {
			return b, nil
		}
		err = cerr
	}
	skipped = append(skipped, "pinned build "+TestsRef+": "+firstLine(err))
	if p, err := r.lookPath("all_reduce_perf"); err == nil {
		b, err := r.candidate(filepath.Dir(p), SourcePath)
		if err == nil {
			fmt.Fprintf(r.Log, "using nccl-tests from %s (%s)\n", b.Dir, skipped[0])
			return b, nil
		}
		skipped = append(skipped, "$PATH "+filepath.Dir(p)+": "+err.Error())
	} else {
		skipped = append(skipped, "$PATH: no all_reduce_perf")
	}
	return Build{}, fmt.Errorf("no usable nccl-tests:\n  %s\npass --nccl-tests-dir to use a build of your own", strings.Join(skipped, "\n  "))
}

// candidate inspects dir and checks it can serve the run.
func (r resolver) candidate(dir string, src Source) (Build, error) {
	mpi, err := r.inspect(dir)
	if err != nil {
		return Build{}, err
	}
	if r.NeedMPI && !mpi {
		return Build{}, errors.New("built without MPI, which a run across hosts needs (rebuild nccl-tests with MPI=1)")
	}
	return Build{Dir: dir, Source: src, MPI: mpi}, nil
}

// inspect reports whether dir's all_reduce_perf links libmpi, reading its
// ELF dynamic section rather than running it.
func inspect(dir string) (bool, error) {
	path := filepath.Join(dir, "all_reduce_perf")
	fi, err := os.Stat(path)
	if err != nil {
		return false, fmt.Errorf("no all_reduce_perf in %s", dir)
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

// buildPinned returns the pinned release built with or without MPI,
// building it into cacheDir the first time. The two builds live side by
// side, so a host used for both single- and multi-node runs builds each
// once.
func buildPinned(ctx context.Context, cacheDir string, mpi bool, logw io.Writer) (string, error) {
	src := filepath.Join(cacheDir, "nccl-tests-"+TestsRef)
	bin, flavor := filepath.Join(src, "build"), "MPI=0"
	if mpi {
		bin, flavor = filepath.Join(src, "build-mpi"), "MPI=1"
	}
	if _, err := os.Stat(filepath.Join(bin, "all_reduce_perf")); err == nil {
		return bin, nil
	}
	cuda := cudaHome()
	if cuda == "" {
		return "", errors.New("no CUDA toolkit (nvcc) found")
	}
	nccl := ncclHome(cuda)
	if nccl == "" {
		return "", errors.New("NCCL headers (nccl.h) not found: install NCCL's development package (libnccl-dev or libnccl-devel) or set NCCL_HOME")
	}
	args := []string{"-j", "CUDA_HOME=" + cuda, "BUILDDIR=" + bin}
	if nccl != systemPrefix && nccl != "/usr/local" {
		args = append(args, "NCCL_HOME="+nccl)
	}
	if mpi {
		home := mpiHome()
		if home == "" {
			return "", errors.New("MPI headers (mpi.h) not found: install MPI's development package (libopenmpi-dev or openmpi-devel) or set MPI_HOME")
		}
		args = append(args, "MPI=1", "MPI_HOME="+home)
	} else {
		args = append(args, "MPI=0")
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(src, "Makefile")); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(logw, "fetching nccl-tests %s\n", TestsRef)
		if err := os.RemoveAll(src); err != nil {
			return "", err
		}
		if err := runCmd(ctx, "", "git", "clone", "--quiet", "--depth=1", "--branch", TestsRef, testsRepo, src); err != nil {
			return "", err
		}
	}
	fmt.Fprintf(logw, "building nccl-tests %s with %s (one time, cached in %s)\n", TestsRef, flavor, bin)
	if err := runCmd(ctx, src, "make", args...); err != nil {
		return "", err
	}
	return bin, nil
}

// systemPrefix is where distribution packages install headers; the
// nccl-tests Makefile finds them there without help.
const systemPrefix = "/usr"

func cudaHome() string {
	if h := os.Getenv("CUDA_HOME"); h != "" {
		return h
	}
	if p, err := exec.LookPath("nvcc"); err == nil {
		return filepath.Dir(filepath.Dir(p))
	}
	if _, err := os.Stat("/usr/local/cuda/bin/nvcc"); err == nil {
		return "/usr/local/cuda"
	}
	return ""
}

// ncclHome is the prefix whose include/ holds nccl.h: $NCCL_HOME, the CUDA
// toolkit (NVIDIA's tarballs and some containers put NCCL there), or a
// prefix the nccl-tests Makefile searches itself (/usr/local, /usr).
func ncclHome(cuda string) string {
	for _, p := range []string{os.Getenv("NCCL_HOME"), cuda, "/usr/local", systemPrefix} {
		if p != "" && exists(filepath.Join(p, "include", "nccl.h")) {
			return p
		}
	}
	return ""
}

// mpiHome is the MPI prefix: $MPI_HOME, else the one mpicc reports.
// Distribution packages keep mpi.h outside /usr/include (Debian:
// /usr/lib/x86_64-linux-gnu/openmpi/include), so mpicc is asked rather
// than guessed.
func mpiHome() string {
	if h := os.Getenv("MPI_HOME"); h != "" && exists(filepath.Join(h, "include", "mpi.h")) {
		return h
	}
	out, err := exec.Command("mpicc", "--showme:incdirs").Output()
	if err != nil {
		return ""
	}
	for _, inc := range strings.Fields(string(out)) {
		if exists(filepath.Join(inc, "mpi.h")) {
			return filepath.Dir(inc)
		}
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

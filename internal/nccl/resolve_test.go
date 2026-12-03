package nccl

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fake is a host: which builds exist and whether each links MPI.
type fake struct {
	pinned    map[bool]string // by MPI flavour; missing: the build fails
	pinnedErr error
	path      string // directory of all_reduce_perf on $PATH, or ""
	mpi       map[string]bool
	built     []bool // pinned flavours requested
}

func (f *fake) resolver(o ResolveOptions) resolver {
	return resolver{
		ResolveOptions: o,
		lookPath: func(string) (string, error) {
			if f.path == "" {
				return "", exec.ErrNotFound
			}
			return filepath.Join(f.path, "all_reduce_perf"), nil
		},
		inspect: func(dir string) (bool, error) {
			mpi, ok := f.mpi[dir]
			if !ok {
				return false, errors.New("no all_reduce_perf in " + dir)
			}
			return mpi, nil
		},
		buildPinned: func(mpi bool) (string, error) {
			f.built = append(f.built, mpi)
			if d, ok := f.pinned[mpi]; ok {
				return d, nil
			}
			return "", f.pinnedErr
		},
	}
}

var errNoHeaders = errors.New("NCCL headers (nccl.h) not found: install libnccl-dev\nmore detail")

func TestResolve(t *testing.T) {
	for _, c := range []struct {
		name    string
		host    fake
		opts    ResolveOptions
		want    Build
		wantErr []string // substrings, all required
	}{{
		name: "pinned preferred on one host",
		host: fake{pinned: map[bool]string{false: "/c/build"}, path: "/usr/local/nccl-tests",
			mpi: map[string]bool{"/c/build": false, "/usr/local/nccl-tests": true}},
		want: Build{Dir: "/c/build", Source: SourcePinned},
	}, {
		// The RTX image: NCCL without headers, an MPI build on $PATH.
		name: "falls back to an MPI build on $PATH, launched as MPI",
		host: fake{pinnedErr: errNoHeaders, path: "/usr/local/nccl-tests", mpi: map[string]bool{"/usr/local/nccl-tests": true}},
		want: Build{Dir: "/usr/local/nccl-tests", Source: SourcePath, MPI: true},
	}, {
		name: "across hosts the pinned build is the MPI flavour",
		host: fake{pinned: map[bool]string{true: "/c/build-mpi"}, mpi: map[string]bool{"/c/build-mpi": true}},
		opts: ResolveOptions{NeedMPI: true},
		want: Build{Dir: "/c/build-mpi", Source: SourcePinned, MPI: true},
	}, {
		name:    "across hosts a plain build on $PATH is skipped with its reason",
		host:    fake{pinnedErr: errors.New("MPI headers (mpi.h) not found"), path: "/opt/nt", mpi: map[string]bool{"/opt/nt": false}},
		opts:    ResolveOptions{NeedMPI: true},
		wantErr: []string{"pinned build v2.22.0: MPI headers (mpi.h) not found", "$PATH /opt/nt: built without MPI", "--nccl-tests-dir"},
	}, {
		name:    "nothing usable lists every reason, first line only",
		host:    fake{pinnedErr: errNoHeaders},
		wantErr: []string{"NCCL headers (nccl.h) not found: install libnccl-dev", "$PATH: no all_reduce_perf"},
	}, {
		name: "explicit directory wins and is inspected",
		host: fake{pinned: map[bool]string{false: "/c/build"}, mpi: map[string]bool{"/mine": true, "/c/build": false}},
		opts: ResolveOptions{Dir: "/mine"},
		want: Build{Dir: "/mine", Source: SourceCustom, MPI: true},
	}, {
		name:    "explicit directory that can't serve the run is an error, not a fallback",
		host:    fake{pinned: map[bool]string{true: "/c/build-mpi"}, mpi: map[string]bool{"/mine": false, "/c/build-mpi": true}},
		opts:    ResolveOptions{Dir: "/mine", NeedMPI: true},
		wantErr: []string{"--nccl-tests-dir /mine: built without MPI"},
	}} {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.host.resolver(c.opts).resolve()
			if len(c.wantErr) > 0 {
				if err == nil {
					t.Fatalf("got %+v, want error", got)
				}
				for _, w := range c.wantErr {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("error %q lacks %q", err, w)
					}
				}
				if strings.Contains(err.Error(), "more detail") {
					t.Errorf("error repeats multi-line detail: %q", err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

func TestResolveExplicitNeverBuilds(t *testing.T) {
	f := fake{mpi: map[string]bool{"/mine": false}}
	if _, err := f.resolver(ResolveOptions{Dir: "/mine"}).resolve(); err != nil {
		t.Fatal(err)
	}
	if len(f.built) != 0 {
		t.Errorf("built pinned %v with an explicit directory", f.built)
	}
}

func TestLinksMPI(t *testing.T) {
	for libs, want := range map[string]bool{
		"libnccl.so.2 libcudart.so.12 libc.so.6":                 false,
		"libmpi.so.40 libnccl.so.2":                              true, // Open MPI
		"libmpi.so.12 libnccl.so.2":                              true, // MPICH, Intel MPI
		"libmpi_cxx.so.40 libnccl.so.2":                          false,
		"libnccl.so.2 libmpich_wrapper.so libmpi_ignore_tlib.so": false,
	} {
		if got := linksMPI(strings.Fields(libs)); got != want {
			t.Errorf("linksMPI(%s) = %v", libs, got)
		}
	}
}

// inspect reads a real ELF's dynamic section. Needs a Linux C compiler.
func TestInspectELF(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a Linux toolchain to produce an ELF")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no cc")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "m.c")
	if err := os.WriteFile(src, []byte("#include <math.h>\nint main(int c,char**v){return (int)sqrt(c);}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-o", filepath.Join(dir, "all_reduce_perf"), src, "-lm").CombinedOutput(); err != nil {
		t.Skipf("cc: %v %s", err, out)
	}
	mpi, err := inspect(dir)
	if err != nil || mpi {
		t.Errorf("inspect = %v, %v; want plain build", mpi, err)
	}
}

func TestInspectRejects(t *testing.T) {
	dir := t.TempDir()
	if _, err := inspect(dir); err == nil || !strings.Contains(err.Error(), "no all_reduce_perf") {
		t.Errorf("missing: %v", err)
	}
	p := filepath.Join(dir, "all_reduce_perf")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := inspect(dir); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Errorf("not executable: %v", err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := inspect(dir); err == nil || !strings.Contains(err.Error(), "not an ELF binary") {
		t.Errorf("script: %v", err)
	}
}

func TestCommand(t *testing.T) {
	base := Config{GPUs: 8, MinBytes: "8", MaxBytes: "8G", Iters: 20}
	plain, mpi := Build{Dir: "/nt"}, Build{Dir: "/nt", MPI: true}
	for _, c := range []struct {
		name    string
		build   Build
		hosts   []string
		root    bool
		want    string // joined command line
		wantErr string
	}{
		{"plain build on one host runs directly", plain, nil, false,
			"/nt/all_reduce_perf -b 8 -e 8G -f 2 -g 8 -w 5 -n 20 -c 1", ""},
		{"MPI build on one host: one process via mpirun, unbound", mpi, nil, true,
			"mpirun -np 1 --bind-to none --mca oob_tcp_if_include 127.0.0.0/8 --mca btl_tcp_if_include 127.0.0.0/8 --allow-run-as-root /nt/all_reduce_perf -b 8 -e 8G -f 2 -g 8 -w 5 -n 20 -c 1", ""},
		{"MPI build across hosts: a rank per GPU", mpi, []string{"a", "b"}, false,
			"mpirun -np 16 -H a:8,b:8 --map-by ppr:8:node --bind-to none -x NCCL_DEBUG=VERSION -x PATH -x LD_LIBRARY_PATH /nt/all_reduce_perf -b 8 -e 8G -f 2 -g 1 -w 10 -n 20 -c 1", ""},
		{"plain build across hosts is refused", plain, []string{"a", "b"}, false, "", "built without MPI"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := base
			cfg.Build, cfg.Hosts = c.build, c.hosts
			name, args, err := cfg.command("all_reduce", nil, c.root)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				return
			}
			if got := strings.Join(slices.Concat([]string{name}, args), " "); err != nil || got != c.want {
				t.Errorf("got  %s (%v)\nwant %s", got, err, c.want)
			}
		})
	}
}

func TestWarmup(t *testing.T) {
	zero, three := 0, 3
	for _, tc := range []struct {
		c    Config
		want int
	}{
		{Config{Iters: 20, Hosts: []string{"a"}}, 5},
		{Config{Iters: 20, Hosts: []string{"a", "b"}}, 10},
		{Config{Iters: 100, Hosts: []string{"a", "b"}}, 50},
		{Config{Iters: 1, Hosts: []string{"a"}}, 1},
		{Config{Iters: 20, Hosts: []string{"a", "b"}, Warmup: &three}, 3},
		{Config{Iters: 20, Hosts: []string{"a"}, Warmup: &zero}, 0},
	} {
		if got := tc.c.warmup(); got != tc.want {
			t.Errorf("iters %d, %d hosts, set %v: warmup %d, want %d", tc.c.Iters, len(tc.c.Hosts), tc.c.Warmup, got, tc.want)
		}
	}
}

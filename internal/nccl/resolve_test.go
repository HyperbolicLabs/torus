package nccl

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fake is a host: which directories hold nccl-tests and whether each links
// MPI, what is on $PATH, the environment and the home directory.
type fake struct {
	mpi     map[string]bool   // directories with a usable all_reduce_perf
	mpiSfx  map[string]bool   // directories with a usable all_reduce_perf_mpi
	bad     map[string]string // directories with an unusable all_reduce_perf, and why
	path    string            // directory of all_reduce_perf on $PATH, or ""
	pathSfx string            // directory of all_reduce_perf_mpi on $PATH, or ""
	env     map[string]string
	home    string
}

func (f fake) resolver(o ResolveOptions) resolver {
	return resolver{
		ResolveOptions: o,
		getenv:         func(k string) string { return f.env[k] },
		lookPath: func(name string) (string, error) {
			dir := f.path
			if name == "all_reduce_perf_mpi" {
				dir = f.pathSfx
			}
			if dir == "" {
				return "", exec.ErrNotFound
			}
			return filepath.Join(dir, name), nil
		},
		homeDir: func() (string, error) {
			if f.home == "" {
				return "", errors.New("no home")
			}
			return f.home, nil
		},
		inspect: func(path string) (bool, error) {
			dir, name := filepath.Split(path)
			dir = filepath.Clean(dir)
			builds := f.mpi
			if name == "all_reduce_perf_mpi" {
				builds = f.mpiSfx
			} else if why, ok := f.bad[dir]; ok {
				return false, errors.New(why)
			}
			mpi, ok := builds[dir]
			if !ok {
				return false, fmt.Errorf("no %s: %w", path, os.ErrNotExist)
			}
			return mpi, nil
		},
	}
}

func TestResolve(t *testing.T) {
	for _, c := range []struct {
		name    string
		host    fake
		opts    ResolveOptions
		want    Build
		wantErr []string // substrings, all required
		notErr  []string // substrings that must not appear
	}{{
		name: "explicit directory wins and is inspected",
		host: fake{path: "/usr/bin", mpi: map[string]bool{"/mine": true, "/usr/bin": false}},
		opts: ResolveOptions{Dir: "/mine"},
		want: Build{Dir: "/mine", Source: SourceCustom, MPI: true},
	}, {
		name:    "explicit directory that can't serve the run is an error, not a fallback",
		host:    fake{path: "/usr/bin", mpi: map[string]bool{"/mine": false, "/usr/bin": true}},
		opts:    ResolveOptions{Dir: "/mine", NeedMPI: true},
		wantErr: []string{"--nccl-tests-dir /mine: built without MPI"},
	}, {
		name: "the environment variable is next",
		host: fake{env: map[string]string{EnvTestsDir: "/env/nt"}, path: "/usr/bin",
			mpi: map[string]bool{"/env/nt": false, "/usr/bin": false}},
		want: Build{Dir: "/env/nt", Source: SourceEnv},
	}, {
		name:    "a wrong environment variable is an error, not a fallback",
		host:    fake{env: map[string]string{EnvTestsDir: "/env/nt"}, path: "/usr/bin", mpi: map[string]bool{"/usr/bin": false}},
		wantErr: []string{EnvTestsDir + "=/env/nt: no all_reduce_perf"},
	}, {
		name: "then $PATH",
		host: fake{path: "/usr/local/bin", mpi: map[string]bool{"/usr/local/bin": false, "/usr/local/nccl-tests/build": false}},
		want: Build{Dir: "/usr/local/bin", Source: SourcePath},
	}, {
		// The Forge RTX image: no nccl-tests on $PATH, an MPI build in
		// /usr/local/nccl-tests, launched through mpirun even on one host.
		name: "then common build directories, in order",
		host: fake{mpi: map[string]bool{"/usr/local/nccl-tests": true, "/opt/nccl-tests/build": false}},
		want: Build{Dir: "/usr/local/nccl-tests", Source: SourceDiscovered, MPI: true},
	}, {
		name: "a checkout in the home directory",
		host: fake{home: "/home/u", mpi: map[string]bool{"/home/u/nccl-tests/build": false}},
		want: Build{Dir: "/home/u/nccl-tests/build", Source: SourceDiscovered},
	}, {
		name: "across hosts a plain build is skipped for an MPI one",
		host: fake{path: "/usr/local/bin", mpi: map[string]bool{"/usr/local/bin": false, "/opt/nccl-tests/build": true}},
		opts: ResolveOptions{NeedMPI: true},
		want: Build{Dir: "/opt/nccl-tests/build", Source: SourceDiscovered, MPI: true},
	}, {
		// NVIDIA's NGC containers: the MPI build as all_reduce_perf_mpi.
		name: "an _mpi-suffixed build on $PATH",
		host: fake{pathSfx: "/usr/local/bin", mpiSfx: map[string]bool{"/usr/local/bin": true}},
		want: Build{Dir: "/usr/local/bin", Source: SourcePath, Suffix: "_mpi", MPI: true},
	}, {
		name: "the plain name is preferred when a directory has both",
		host: fake{path: "/nt", pathSfx: "/nt", mpi: map[string]bool{"/nt": false}, mpiSfx: map[string]bool{"/nt": true}},
		want: Build{Dir: "/nt", Source: SourcePath},
	}, {
		name: "across hosts the _mpi build in the same directory serves when the plain one can't",
		host: fake{path: "/nt", pathSfx: "/nt", mpi: map[string]bool{"/nt": false}, mpiSfx: map[string]bool{"/nt": true}},
		opts: ResolveOptions{NeedMPI: true},
		want: Build{Dir: "/nt", Source: SourcePath, Suffix: "_mpi", MPI: true},
	}, {
		name: "an explicit directory holding only the _mpi build",
		host: fake{mpiSfx: map[string]bool{"/mine": true}},
		opts: ResolveOptions{Dir: "/mine"},
		want: Build{Dir: "/mine", Source: SourceCustom, Suffix: "_mpi", MPI: true},
	}, {
		name: "nothing found fails fast with where it looked and how to build",
		host: fake{home: "/home/u"},
		wantErr: []string{"nccl-tests not found (looked in $PATH, /usr/local/nccl-tests/build", "~/nccl-tests/build)",
			"git clone https://github.com/NVIDIA/nccl-tests && make -C nccl-tests -j\n", "--nccl-tests-dir", EnvTestsDir},
		notErr: []string{"MPI=1", "skipped"},
	}, {
		name: "unusable builds are listed with their reasons; across hosts it says how to build with MPI",
		host: fake{path: "/usr/local/bin", mpi: map[string]bool{"/usr/local/bin": false},
			bad: map[string]string{"/opt/nccl-tests/build": "/opt/nccl-tests/build/all_reduce_perf is not executable"}},
		opts: ResolveOptions{NeedMPI: true},
		wantErr: []string{"skipped /usr/local/bin: built without MPI", "skipped /opt/nccl-tests/build: /opt/nccl-tests/build/all_reduce_perf is not executable",
			"make -C nccl-tests -j MPI=1", "same path on every host"},
	}} {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.host.resolver(c.opts).resolve()
			if len(c.wantErr) > 0 {
				if err == nil {
					t.Fatalf("got %+v, want error", got)
				}
				for _, w := range c.wantErr {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("error lacks %q:\n%s", w, err)
					}
				}
				for _, w := range c.notErr {
					if strings.Contains(err.Error(), w) {
						t.Errorf("error has %q:\n%s", w, err)
					}
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %+v, %v; want %+v", got, err, c.want)
			}
		})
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
	mpi, err := inspect(filepath.Join(dir, "all_reduce_perf"))
	if err != nil || mpi {
		t.Errorf("inspect = %v, %v; want plain build", mpi, err)
	}
}

func TestInspectRejects(t *testing.T) {
	p := filepath.Join(t.TempDir(), "all_reduce_perf")
	if _, err := inspect(p); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := inspect(p); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Errorf("not executable: %v", err)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := inspect(p); err == nil || !strings.Contains(err.Error(), "not an ELF binary") {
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
		{"an _mpi-suffixed build runs under its own name", Build{Dir: "/nt", Suffix: "_mpi", MPI: true}, nil, false,
			"mpirun -np 1 --bind-to none --mca oob_tcp_if_include 127.0.0.0/8 --mca btl_tcp_if_include 127.0.0.0/8 /nt/all_reduce_perf_mpi -b 8 -e 8G -f 2 -g 8 -w 5 -n 20 -c 1", ""},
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

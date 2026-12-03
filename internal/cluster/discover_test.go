package cluster

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverPrecedence(t *testing.T) {
	saved := mpiHostfiles
	mpiHostfiles = nil
	t.Cleanup(func() { mpiHostfiles = saved })
	dir := t.TempDir()
	hf := filepath.Join(dir, "hostfile")
	if err := os.WriteFile(hf, []byte("# workers\nnode-a slots=8\nnode-b slots=8\nnode-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		o    Options
		env  map[string]string
		want Plan
	}{
		{"default single", Options{}, nil, Plan{Source: SourceSingle}},
		{"flag wins", Options{Hosts: []string{"x", "y", "x"}, Hostfile: hf}, nil, Plan{Hosts: []string{"x", "y"}, Source: SourceFlag}},
		{"single-node overrides", Options{Hosts: []string{"x", "y"}, SingleNode: true}, nil, Plan{Source: SourceSingle}},
		{"hostfile flag", Options{Hostfile: hf}, nil, Plan{Hosts: []string{"node-a", "node-b"}, Source: SourceHostfile}},
		{"mpi env hostfile", Options{}, map[string]string{"OMPI_MCA_orte_default_hostfile": hf}, Plan{Hosts: []string{"node-a", "node-b"}, Source: SourceMPI}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Discover(ctx, tc.o, env(tc.env))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

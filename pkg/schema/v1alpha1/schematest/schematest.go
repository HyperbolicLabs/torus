// Package schematest holds golden v1alpha1 submission documents: real
// benchmark results that the CLI produces and the results service must
// accept. They are the contract between the two, so they are importable
// rather than kept in a testdata directory: the service's tests read them
// from the version of this module it builds against.
package schematest

import (
	"embed"
	"io/fs"
	"path"
	"sort"
)

//go:embed payloads/*.json
var payloads embed.FS

// Names lists the golden documents, sorted, e.g. "h200-sxm-8gpu.json".
func Names() []string {
	ents, err := fs.ReadDir(payloads, "payloads")
	if err != nil {
		panic(err) // embedded at build time
	}
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// Payload returns a copy of the named golden document. It panics if there
// is no such document, since the names are fixed at build time.
func Payload(name string) []byte {
	b, err := payloads.ReadFile(path.Join("payloads", name))
	if err != nil {
		panic("schematest: no payload " + name)
	}
	return b
}

// Package identity derives content-addressed digests for hardware.
//
// Identities are layered like container image layers: a component digest is a
// hash of a raw identifier (GPU serial, NIC GUID, ...); a host digest is a hash
// of its sorted component digests; a fabric digest is a hash of its sorted
// host digests. Raw identifiers never leave the machine, and the public
// service re-keys every digest with a private pepper before publishing it so
// published IDs cannot be brute-forced from known serial ranges.
package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// Component returns the digest for a raw identifier of the given kind.
// It returns "" when raw is empty or a known placeholder.
func Component(kind, raw string) string {
	raw = strings.TrimSpace(raw)
	switch strings.ToLower(raw) {
	case "", "n/a", "[n/a]", "not specified", "to be filled by o.e.m.", "0", "00000000":
		return ""
	}
	return digest(v1alpha1.DigestDomain(kind) + raw)
}

// Compose returns the digest of a set of child digests, independent of order.
func Compose(kind string, children []string) string {
	c := make([]string, 0, len(children))
	for _, d := range children {
		if d != "" {
			c = append(c, d)
		}
	}
	sort.Strings(c)
	return digest(v1alpha1.DigestDomain(kind) + strings.Join(c, "\n"))
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return v1alpha1.DigestAlgorithm + ":" + hex.EncodeToString(sum[:])
}

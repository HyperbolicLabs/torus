package v1alpha1

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// MaxLabels is how many labels a submission may carry.
const MaxLabels = 8

var labelRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)

// reservedLabels are words a label key may not contain. Each makes a claim
// about where a run came from that a reader would take on trust, and an
// anonymous submission can't back it: anyone could publish poor numbers
// as someone else's cloud. They stay reserved until submissions are
// authenticated, and then belong to verified submitters.
var reservedLabels = []string{"provider", "region"}

// ValidateLabels checks submitter-chosen labels: at most MaxLabels, keys
// and values short and plain (they are published verbatim), and no key
// naming a provider or region. Servers reject a submission whose labels
// fail with 422; the CLI checks --label before a run.
func ValidateLabels(labels map[string]string) error {
	if len(labels) > MaxLabels {
		return fmt.Errorf("at most %d labels are allowed", MaxLabels)
	}
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		v := labels[k]
		if !labelRE.MatchString(k) || !labelRE.MatchString(v) {
			return fmt.Errorf("label %q: keys and values must match %s", k, labelRE)
		}
		if w := reservedIn(k); w != "" {
			return fmt.Errorf("label %q: %s labels are reserved until submissions are authenticated, since they can't be verified", k, w)
		}
	}
	return nil
}

// reservedIn returns the reserved word key contains, ignoring case and
// separators (so Provider, cloud_provider and aws-region all count).
func reservedIn(key string) string {
	k := strings.Map(func(r rune) rune {
		if r == '.' || r == '_' || r == '-' {
			return -1
		}
		return r
	}, strings.ToLower(key))
	for _, w := range reservedLabels {
		if strings.Contains(k, w) {
			return w
		}
	}
	return ""
}

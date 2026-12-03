package public

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/HyperbolicLabs/torus/internal/cpuid"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

var (
	brandNoise = regexp.MustCompile(`\((R|TM|tm)\)|\bCPU\b|@.*$|\d+-Core|\bProcessor\b`)
	spaces     = regexp.MustCompile(`\s+`)
)

// cpuName is the name shown for a host CPU: the tidied brand string, or,
// when a hypervisor masked it, the product line and microarchitecture
// derived from the CPUID numbers.
func cpuName(c *v1alpha1.CPU) string {
	if !cpuid.Masked(c.Model) {
		return truncate(strings.TrimSpace(spaces.ReplaceAllString(brandNoise.ReplaceAllString(c.Model, " "), " ")), 64)
	}
	arch := cpuid.Microarchitecture(c.Vendor, c.Family, c.ModelID)
	line := map[string]string{cpuid.Intel: "Intel Xeon", cpuid.AMD: "AMD EPYC"}[c.Vendor]
	switch {
	case arch != "" && line != "":
		return line + " (" + arch + ")"
	case arch != "":
		return arch
	case line != "":
		return fmt.Sprintf("%s (family %d, model %#x)", line, c.Family, c.ModelID)
	}
	return ""
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

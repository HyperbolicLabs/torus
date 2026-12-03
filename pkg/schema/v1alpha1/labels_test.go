package v1alpha1

import (
	"strings"
	"testing"
)

func TestValidateLabels(t *testing.T) {
	for _, ok := range []map[string]string{nil, {"rack": "a12"}, {"team": "infra", "run": "3"}} {
		if err := ValidateLabels(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, k := range []string{"provider", "Provider", "cloud_provider", "provider.name", "region", "aws-region", "SubRegion", "PROV-IDER"} {
		err := ValidateLabels(map[string]string{k: "x"})
		if err == nil || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("%q: %v, want reserved", k, err)
		}
	}
	for _, bad := range []map[string]string{{"rack": "a b"}, {"": "x"}, {"k": strings.Repeat("v", 64)}} {
		if err := ValidateLabels(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	many := map[string]string{}
	for i := range MaxLabels + 1 {
		many[string(rune('a'+i))] = "x"
	}
	if err := ValidateLabels(many); err == nil {
		t.Error("too many labels accepted")
	}
}

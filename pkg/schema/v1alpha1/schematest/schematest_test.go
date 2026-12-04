package schematest_test

import (
	"encoding/json"
	"testing"

	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1/schematest"
)

func TestPayloadsValidate(t *testing.T) {
	names := schematest.Names()
	if len(names) < 2 {
		t.Fatalf("want at least 2 golden payloads, got %v", names)
	}
	for _, name := range names {
		var s v1alpha1.Submission
		if err := json.Unmarshal(schematest.Payload(name), &s); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := s.Validate(v1alpha1.DefaultLimits); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPayloadIsACopy(t *testing.T) {
	name := schematest.Names()[0]
	b := schematest.Payload(name)
	b[0] = 'x'
	if schematest.Payload(name)[0] == 'x' {
		t.Fatal("Payload returned shared bytes")
	}
}

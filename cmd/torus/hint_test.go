package main

import "testing"

func TestSubmitHint(t *testing.T) {
	const path = "/home/u/.cache/torus/results/r.json"
	if got, want := submitHint(defaultEndpoint, path), "torus submit "+path; got != want {
		t.Errorf("default endpoint: got %q, want %q", got, want)
	}
	ep := "https://torus.staging.hyperbolic.ai/v1/submissions"
	if got, want := submitHint(ep, path), "torus submit --endpoint "+ep+" "+path; got != want {
		t.Errorf("other endpoint: got %q, want %q", got, want)
	}
}

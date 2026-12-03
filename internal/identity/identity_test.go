package identity

import "testing"

func TestComposeOrderIndependent(t *testing.T) {
	a, b := Component("gpu", "1650123456789"), Component("gpu", "1650123456790")
	if Compose("host", []string{a, b}) != Compose("host", []string{b, a, ""}) {
		t.Fatal("compose must ignore order and empty digests")
	}
}

func TestComponentDomainSeparated(t *testing.T) {
	if Component("gpu", "x") == Component("nic", "x") {
		t.Fatal("kinds must not collide")
	}
	if Component("board", "To Be Filled By O.E.M.") != "" {
		t.Fatal("placeholder serials must be dropped")
	}
}

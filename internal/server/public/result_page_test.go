package public

import (
	"net/http"
	"strings"
	"testing"
)

// In a VM the CPU topology is whatever the guest is shown, so the result
// page gives vCPUs, not sockets and cores.
func TestResultCPUInVM(t *testing.T) {
	f := newFixture(t)
	vm := f.submit(t, golden(t), http.StatusCreated).ID
	metal := f.submit(t, mutate(t, func(d map[string]any) {
		delete(d["environment"].(map[string]any), "virtualized")
	}), http.StatusCreated).ID

	body := f.do("GET", "/r/"+vm, nil).Body.String()
	if !strings.Contains(body, "vCPUs, as the kvm VM reports them") || strings.Contains(body, " sockets · ") {
		t.Error("VM result: want vCPUs, not sockets")
	}
	body = f.do("GET", "/r/"+metal, nil).Body.String()
	if strings.Contains(body, "vCPUs") || !strings.Contains(body, " threads") {
		t.Error("bare-metal result: want sockets, cores and threads")
	}
}

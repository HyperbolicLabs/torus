package public

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestHostKind(t *testing.T) {
	for virt, want := range map[string]string{
		"": "", "none": "bare-metal", "kvm": "vm", "amazon": "vm", "microsoft": "vm",
		"docker": "container", "wsl": "container", "systemd-nspawn": "container",
	} {
		if got := hostKind(virt); got != want {
			t.Errorf("hostKind(%q) = %q, want %q", virt, got, want)
		}
	}
}

// The list and API say VM or bare metal, from the stored column.
func TestListHost(t *testing.T) {
	f := newFixture(t)
	f.submit(t, golden(t), http.StatusCreated) // kvm
	f.submit(t, mutate(t, func(d map[string]any) {
		d["environment"].(map[string]any)["virtualized"] = "none"
	}), http.StatusCreated)
	f.submit(t, mutate(t, func(d map[string]any) {
		delete(d["environment"].(map[string]any), "virtualized")
		d["metadata"].(map[string]any)["labels"] = map[string]any{"variant": "unknown"}
	}), http.StatusCreated)

	var list struct {
		Items []ResultCard `json:"items"`
	}
	if err := json.Unmarshal(f.do("GET", "/v1/results", nil).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range list.Items {
		got[c.Host+"/"+c.Virtualization]++
	}
	if len(list.Items) != 3 || got["vm/kvm"] != 1 || got["bare-metal/none"] != 1 || got["/"] != 1 {
		t.Errorf("API hosts: %v", got)
	}
	body := f.do("GET", "/results", nil).Body.String()
	for _, want := range []string{">Host</th>", ">VM<span class=\"meta\">kvm</span>", ">Bare metal</td>"} {
		if !strings.Contains(body, want) {
			t.Errorf("list lacks %q", want)
		}
	}
}

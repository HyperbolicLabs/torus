package collect

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseSMI(t *testing.T) {
	f, err := os.Open("testdata/nvidia-smi-8xh200.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	l, err := parseSMI(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.GPUs) != 8 || l.Driver != "580.178.04" {
		t.Fatalf("gpus=%d driver=%q", len(l.GPUs), l.Driver)
	}
	g := l.GPUs[0]
	if leadingNumber(g.FB.Total) != 143771 || leadingNumber(g.Power.Limit) != 700 {
		t.Errorf("mem=%q power=%q", g.FB.Total, g.Power.Limit)
	}
}

func TestNormalizeSKU(t *testing.T) {
	for _, tc := range []struct {
		product string
		nvlink  bool
		want    string
	}{
		{"NVIDIA H200", true, "H200-SXM"},
		{"NVIDIA H100 80GB HBM3", true, "H100-SXM"},
		{"NVIDIA H100 PCIe", false, "H100-PCIe"},
		{"NVIDIA H200 NVL", true, "H200-NVL"},
		{"NVIDIA B200", true, "B200-SXM"},
		{"NVIDIA GB300", true, "GB300-NVL"},
		// HGX B300 reports its module in the name.
		{"NVIDIA B300 SXM6 AC", true, "B300-SXM"},
		{"NVIDIA B300 SXM6 AC", false, "B300-SXM"},
		{"NVIDIA RTX PRO 6000 Blackwell Server Edition", false, "RTX-PRO-6000"},
		// Some product names carry the form factor and memory size.
		{"NVIDIA A100-SXM4-40GB", true, "A100-SXM"},
		{"NVIDIA A100-SXM4-80GB", true, "A100-SXM"},
		// A one-GPU SXM VM has no NVLink peer; the name still says SXM.
		{"NVIDIA A100-SXM4-80GB", false, "A100-SXM"},
		{"NVIDIA A100 80GB PCIe", false, "A100-PCIe"},
		{"NVIDIA A100-PCIE-40GB", false, "A100-PCIe"},
	} {
		if got := normalizeSKU(tc.product, tc.nvlink); got != tc.want {
			t.Errorf("normalizeSKU(%q) = %q, want %q", tc.product, got, tc.want)
		}
	}
}

func TestStripANSI(t *testing.T) {
	if got := stripANSI("\x1b[4mGPU0\x1b[0m"); got != "GPU0" {
		t.Errorf("got %q", got)
	}
}

func TestCPUIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, cpuinfo string
		vendor        string
		family, model int
	}{
		{"kvm masked brand", "processor\t: 0\nvendor_id\t: GenuineIntel\ncpu family\t: 6\nmodel\t\t: 143\nmodel name\t: 06/8f\n\nprocessor\t: 1\nmodel\t\t: 1\n", "GenuineIntel", 6, 0x8f},
		{"grace", "processor\t: 0\nBogoMIPS\t: 2000.00\nCPU implementer\t: 0x41\nCPU architecture: 8\nCPU variant\t: 0x0\nCPU part\t: 0xd4f\n", "ARM", 0x41, 0xd4f},
	} {
		v, f, m := cpuIdentity(tc.cpuinfo)
		if v != tc.vendor || f != tc.family || m != tc.model {
			t.Errorf("%s: got %s %#x %#x, want %s %#x %#x", tc.name, v, f, m, tc.vendor, tc.family, tc.model)
		}
	}
}

func TestNCCLSettings(t *testing.T) {
	dir := t.TempDir()
	user, etc := filepath.Join(dir, "user.conf"), filepath.Join(dir, "etc.conf")
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(user, "# a comment\nNCCL_ALGO=Ring\nNCCL_ALGO=Tree\nNCCL_BUFFSIZE=8388608\r\nUCX_TLS=rc\nnot a setting\n")
	write(etc, "NCCL_BUFFSIZE=4194304\nNCCL_IB_HCA=mlx5_0\nNCCL_PROTO=Simple\nNCCL_SOCKET_IFNAME=eth0\n")

	got := redactNCCL(ncclSettings(
		[]string{"PATH=/bin", "NCCL_IB_HCA=mlx5_1", "NCCL_PROTO="},
		[]string{user, filepath.Join(dir, "missing.conf"), etc},
	))
	want := map[string]string{
		"NCCL_IB_HCA":        "mlx5_1",     // the environment beats the files
		"NCCL_PROTO":         "",           // even when set to nothing
		"NCCL_ALGO":          "Ring",       // a name's first line wins
		"NCCL_BUFFSIZE":      "8388608",    // an earlier file beats a later one
		"NCCL_SOCKET_IFNAME": "<redacted>", // file values are redacted too
	}
	if !maps.Equal(got, want) {
		t.Errorf("ncclSettings = %v, want %v", got, want)
	}
	if got := redactNCCL(ncclSettings([]string{"PATH=/bin"}, []string{filepath.Join(dir, "missing.conf")})); got != nil {
		t.Errorf("no settings = %v, want nil", got)
	}
}

func TestNCCLConfFiles(t *testing.T) {
	for _, c := range []struct {
		confFile, home string
		want           []string
	}{
		{"", "/home/u", []string{"/home/u/.nccl.conf", "/etc/nccl.conf"}},
		{"/opt/nccl.conf", "/home/u", []string{"/opt/nccl.conf", "/etc/nccl.conf"}},
		{"", "", []string{"/etc/nccl.conf"}},
	} {
		if got := ncclConfFiles(c.confFile, c.home); !slices.Equal(got, c.want) {
			t.Errorf("ncclConfFiles(%q, %q) = %v, want %v", c.confFile, c.home, got, c.want)
		}
	}
}

func TestVirtFromSystem(t *testing.T) {
	bare := "processor\t: 0\nflags\t\t: fpu vme sse2 avx512f\n"
	guest := "processor\t: 0\nflags\t\t: fpu vme hypervisor sse2\n"
	for _, c := range []struct{ name, cpuinfo, vendor, product, want string }{
		{"bare metal", bare, "Supermicro", "SYS-A22GA-NBRT", "none"},
		{"kvm by DMI", guest, "QEMU", "Standard PC (Q35 + ICH9, 2009)", "kvm"},
		{"hypervisor hides the CPU flag", bare, "QEMU", "Standard PC", "kvm"},
		{"cloud vendor", guest, "Alibaba Cloud", "Alibaba Cloud ECS", "kvm"},
		{"unknown hypervisor", guest, "", "", "vm-other"},
		{"a flag that only contains the word", "flags\t: fpu nohypervisorx\n", "", "", "none"},
		{"no CPU flags to read", "processor\t: 0\nFeatures\t: fp asimd\n", "", "", ""},
		{"nothing readable", "", "", "", ""},
	} {
		if got := virtFromSystem(c.cpuinfo, c.vendor, c.product); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

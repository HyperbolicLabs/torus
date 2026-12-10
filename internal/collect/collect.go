// Package collect gathers a host inventory without cgo, using nvidia-smi,
// sysfs and procfs so the torus binary stays fully static.
package collect

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/HyperbolicLabs/torus/internal/identity"
	"github.com/HyperbolicLabs/torus/pkg/cpuid"
	"github.com/HyperbolicLabs/torus/pkg/schema/v1alpha1"
)

// Options controls which optional sections are collected.
type Options struct {
	// IncludeCPU and IncludeMemory are opt-out for privacy-conscious users.
	IncludeCPU    bool
	IncludeMemory bool
}

// Host collects the inventory and environment of the local machine.
func Host(ctx context.Context, o Options) (*v1alpha1.Host, *v1alpha1.Env, error) {
	out, err := exec.CommandContext(ctx, "nvidia-smi", "-q", "-x").Output()
	if err != nil {
		return nil, nil, err
	}
	smi, err := parseSMI(bytes.NewReader(out))
	if err != nil {
		return nil, nil, err
	}
	topo, _ := exec.CommandContext(ctx, "nvidia-smi", "topo", "-m").Output()
	topology := stripANSI(string(topo))

	h := &v1alpha1.Host{Topology: topology}
	nvlink := nvlinkCell.MatchString(topology)
	for i, g := range smi.GPUs {
		d := identity.Component("gpu", g.UUID)
		h.GPUs = append(h.GPUs, v1alpha1.GPU{
			Index:        i,
			Product:      g.Product,
			SKU:          normalizeSKU(g.Product, nvlink),
			Architecture: g.Architecture,
			MemoryMiB:    int64(leadingNumber(g.FB.Total)),
			PCIBusID:     g.PCI.BusID,
			PowerLimitW:  leadingNumber(g.Power.Limit),
			Digest:       d,
		})
		h.Components = append(h.Components, v1alpha1.Component{Kind: "gpu", Digest: d})
	}
	h.NICs = rdmaNICs()
	for _, n := range h.NICs {
		if n.Digest != "" {
			h.Components = append(h.Components, v1alpha1.Component{Kind: "nic", Digest: n.Digest})
		}
	}
	if d := identity.Component("board", readTrim("/sys/class/dmi/id/board_serial")); d != "" {
		h.Components = append(h.Components, v1alpha1.Component{Kind: "board", Digest: d})
	}
	digests := make([]string, len(h.Components))
	for i, c := range h.Components {
		digests[i] = c.Digest
	}
	h.Digest = identity.Compose("host", digests)

	if o.IncludeCPU {
		h.CPU = cpuInfo(ctx)
	}
	if o.IncludeMemory {
		h.Memory = memInfo()
	}

	env := &v1alpha1.Env{
		Kernel:        readTrim("/proc/sys/kernel/osrelease"),
		OS:            osPrettyName(),
		Driver:        smi.Driver,
		CUDA:          smi.CUDA,
		Container:     inContainer(),
		NCCLVariables: NCCLSettings(),
	}
	env.Virtualized = virtualization(ctx)
	return h, env, nil
}

// virtualization says what the machine is: "none" for bare metal, the
// hypervisor's name for a VM, or "" when it can't tell. Env.Container
// records a container separately, so this asks about the machine under
// it: --vm keeps systemd-detect-virt from answering "docker" instead.
func virtualization(ctx context.Context) string {
	// systemd-detect-virt prints "none" and exits 1 on bare metal, so keep
	// what it printed whatever its status: "none" is an answer, and an
	// empty value means it couldn't run.
	v, _ := exec.CommandContext(ctx, "systemd-detect-virt", "--vm").Output()
	if s := strings.TrimSpace(string(v)); s != "" {
		return s
	}
	// Slim container images don't ship systemd-detect-virt; the kernel
	// still shows the machine through /proc and /sys.
	return virtFromSystem(readTrim("/proc/cpuinfo"),
		readTrim("/sys/class/dmi/id/sys_vendor"), readTrim("/sys/class/dmi/id/product_name"))
}

// dmiHypervisors maps text found in the DMI vendor or product name to
// systemd-detect-virt's name for that hypervisor.
var dmiHypervisors = []struct{ match, name string }{
	{"kvm", "kvm"}, {"qemu", "kvm"}, {"openstack", "kvm"}, {"vmware", "vmware"},
	{"microsoft corporation virtual", "microsoft"}, {"virtualbox", "oracle"}, {"innotek", "oracle"},
	{"xen", "xen"}, {"amazon ec2", "amazon"}, {"google", "google"},
	{"alibaba cloud", "kvm"}, {"parallels", "parallels"}, {"bhyve", "bhyve"},
}

// virtFromSystem is virtualization's fallback, from the contents of
// /proc/cpuinfo and the DMI vendor and product name. DMI comes first: it
// names the hypervisor, and a hypervisor can hide the CPU flag from its
// guest. Bare metal is only claimed when the CPU flags are there to read
// and none says hypervisor.
func virtFromSystem(cpuinfo, sysVendor, productName string) string {
	dmi := strings.ToLower(sysVendor + " " + productName)
	for _, h := range dmiHypervisors {
		if strings.Contains(dmi, h.match) {
			return h.name
		}
	}
	for _, line := range strings.Split(cpuinfo, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "flags" {
			continue
		}
		if slices.Contains(strings.Fields(val), "hypervisor") {
			return "vm-other" // systemd-detect-virt's name for an unrecognized hypervisor
		}
		return "none"
	}
	return ""
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// rdmaNICs lists RDMA devices from /sys/class/infiniband (IB and RoCE).
func rdmaNICs() []v1alpha1.NIC {
	devs, _ := filepath.Glob("/sys/class/infiniband/*")
	var nics []v1alpha1.NIC
	for _, d := range devs {
		port := filepath.Join(d, "ports", "1")
		rate := readTrim(filepath.Join(port, "rate")) // "200 Gb/sec (2X NDR)"
		gbps, _ := strconv.Atoi(strings.Fields(rate + " 0")[0])
		nics = append(nics, v1alpha1.NIC{
			Name:     filepath.Base(d),
			LinkType: readTrim(filepath.Join(port, "link_layer")),
			RateGbps: gbps,
			Digest:   identity.Component("nic", readTrim(filepath.Join(d, "node_guid"))),
		})
	}
	return nics
}

func cpuInfo(ctx context.Context) *v1alpha1.CPU {
	c := &v1alpha1.CPU{Threads: runtime.NumCPU()}
	out, err := exec.CommandContext(ctx, "lscpu").Output()
	if err != nil {
		return c
	}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		n, _ := strconv.Atoi(v)
		switch strings.TrimSpace(k) {
		case "Model name":
			c.Model = v
		case "Socket(s)":
			c.Sockets = n
		case "Core(s) per socket":
			c.Cores = n
		}
	}
	c.Cores *= max(c.Sockets, 1)
	c.Vendor, c.Family, c.ModelID = cpuIdentity(readTrim("/proc/cpuinfo"))
	c.NUMANodes = numaNodes("/sys/devices/system/node")
	return c
}

// cpuIdentity reads the vendor and numeric family/model from /proc/cpuinfo.
// Unlike the brand string, hypervisors pass these through.
func cpuIdentity(cpuinfo string) (vendor string, family, model int) {
	for _, line := range strings.Split(cpuinfo, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		n, err := strconv.ParseInt(v, 0, 32) // Arm reports hex ("0x41")
		switch {
		case k == "vendor_id" && vendor == "":
			vendor = v
		case k == "cpu family" && family == 0 && err == nil:
			family = int(n)
		case k == "model" && model == 0 && err == nil:
			model = int(n)
		case k == "CPU implementer" && vendor == "" && err == nil:
			vendor, family = cpuid.ArmVendor(int(n)), int(n)
		case k == "CPU part" && model == 0 && err == nil:
			model = int(n)
		}
		if line == "" && vendor != "" {
			break // the first processor block is enough
		}
	}
	return vendor, family, model
}

func numaNodes(dir string) int {
	m, _ := filepath.Glob(filepath.Join(dir, "node[0-9]*"))
	return len(m)
}

func memInfo() *v1alpha1.Memory {
	for _, line := range strings.Split(readTrim("/proc/meminfo"), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			return &v1alpha1.Memory{TotalBytes: kb * 1024}
		}
	}
	return nil
}

func osPrettyName() string {
	for _, line := range strings.Split(readTrim("/etc/os-release"), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return runtime.GOOS
}

func inContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return os.Getenv("container") != ""
}

// NCCLEnv returns this process's NCCL_* environment variables, which
// materially affect results. Values that may carry addresses are redacted.
func NCCLEnv() map[string]string {
	return redactNCCL(ncclSettings(os.Environ(), nil))
}

// NCCLSettings returns the NCCL_* settings NCCL uses on this host: the
// environment, then the files NCCL itself reads for whatever the
// environment leaves unset. Values that may carry addresses are redacted.
func NCCLSettings() map[string]string {
	home, _ := os.UserHomeDir()
	return redactNCCL(ncclSettings(os.Environ(), ncclConfFiles(os.Getenv("NCCL_CONF_FILE"), home)))
}

// ncclConfFiles lists NCCL's configuration files in the order it reads
// them (initEnv in NCCL's src/misc/param.cc): $NCCL_CONF_FILE, or else
// ~/.nccl.conf, and then /etc/nccl.conf. NCCL before 2.23 doesn't know
// NCCL_CONF_FILE and always reads ~/.nccl.conf.
func ncclConfFiles(confFile, home string) []string {
	var files []string
	switch {
	case confFile != "":
		files = append(files, confFile)
	case home != "":
		files = append(files, filepath.Join(home, ".nccl.conf"))
	}
	return append(files, "/etc/nccl.conf")
}

// ncclSettings merges environ with the settings in files the way NCCL
// does: it setenv()s each file line without overwriting, so the
// environment beats every file, an earlier file beats a later one and a
// name's first line in a file beats its later ones. Files that can't be
// read are skipped, as NCCL skips them.
func ncclSettings(environ, files []string) map[string]string {
	m := map[string]string{}
	set := func(k, v string) {
		if _, ok := m[k]; !ok && strings.HasPrefix(k, "NCCL_") {
			m[k] = v
		}
	}
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		set(k, v)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSuffix(line, "\r")
			// NCCL's parser: a comment starts at column 0, the name is
			// everything before the first '=', and nothing is trimmed.
			if strings.HasPrefix(line, "#") {
				continue
			}
			if k, v, ok := strings.Cut(line, "="); ok {
				set(k, v)
			}
		}
	}
	return m
}

func redactNCCL(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	for k := range m {
		if strings.Contains(k, "IFNAME") || strings.Contains(k, "ADDR") || strings.Contains(k, "HOST") {
			m[k] = "<redacted>"
		}
	}
	return m
}

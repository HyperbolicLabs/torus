package public

// hostKind sorts systemd-detect-virt's answer into what a reader needs:
// "vm", "bare-metal" or "container"; "" when the client didn't report it.
// systemd-detect-virt answers "none" on bare metal, a container technology
// inside a container, and otherwise the hypervisor ("kvm", "vmware",
// "amazon", …), so anything it names that isn't a container is a VM.
func hostKind(virt string) string {
	switch {
	case virt == "":
		return ""
	case virt == "none":
		return "bare-metal"
	case containerVirt[virt]:
		return "container"
	default:
		return "vm"
	}
}

// containerVirt is systemd-detect-virt's container identifiers.
var containerVirt = map[string]bool{
	"openvz": true, "lxc": true, "lxc-libvirt": true, "systemd-nspawn": true,
	"docker": true, "podman": true, "rkt": true, "wsl": true, "proot": true,
	"pouch": true, "container-other": true,
}

// hostLabel is hostKind for people.
func hostLabel(virt string) string {
	switch hostKind(virt) {
	case "vm":
		return "VM"
	case "bare-metal":
		return "Bare metal"
	case "container":
		return "Container"
	}
	return ""
}

package collect

import (
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// smiLog is the subset of `nvidia-smi -q -x` that torus reads.
type smiLog struct {
	Driver string   `xml:"driver_version"`
	CUDA   string   `xml:"cuda_version"`
	GPUs   []smiGPU `xml:"gpu"`
}

type smiGPU struct {
	Product      string `xml:"product_name"`
	Architecture string `xml:"product_architecture"`
	Serial       string `xml:"serial"`
	UUID         string `xml:"uuid"`
	PCI          struct {
		BusID    string `xml:"pci_bus_id"`
		DeviceID string `xml:"pci_device_id"`
	} `xml:"pci"`
	FB struct {
		Total string `xml:"total"`
	} `xml:"fb_memory_usage"`
	Power struct {
		Limit string `xml:"current_power_limit"`
	} `xml:"gpu_power_readings"`
}

func parseSMI(r io.Reader) (*smiLog, error) {
	var l smiLog
	if err := xml.NewDecoder(r).Decode(&l); err != nil {
		return nil, fmt.Errorf("decode nvidia-smi xml: %w", err)
	}
	return &l, nil
}

// leadingNumber parses values such as "143771 MiB" or "700.00 W".
func leadingNumber(s string) float64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

var nvlinkCell = regexp.MustCompile(`\bNV\d+\b`)

// normalizeSKU maps an NVIDIA product name to a canonical SKU such as
// "H200-SXM". Form factor is inferred from NVLink presence because product
// names do not carry it reliably.
func normalizeSKU(product string, nvlink bool) string {
	p := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(product, "NVIDIA ")))
	f := strings.Fields(p)
	if len(f) == 0 {
		return "UNKNOWN"
	}
	switch {
	case strings.Contains(p, "RTX PRO 6000"):
		return "RTX-PRO-6000"
	case strings.HasPrefix(p, "GB"):
		return f[0] + "-NVL"
	case strings.Contains(p, "NVL"):
		return f[0] + "-NVL"
	case strings.Contains(p, "PCIE"):
		return f[0] + "-PCIe"
	case nvlink:
		return f[0] + "-SXM"
	default:
		return f[0] + "-PCIe"
	}
}

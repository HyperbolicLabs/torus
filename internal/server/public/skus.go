package public

// intraNodeBusBW is the theoretical per-GPU bus bandwidth bound, in GB/s,
// for each SKU's intra-node interconnect. It bounds every run, since a
// multi-node collective can't beat the links inside a node. A result whose
// peak busbw exceeds busBWTolerance times the bound is quarantined. SKUs
// missing from the table are not bounds-checked.
//
// Values are deliberately round. Corrections are welcome as PRs: cite the
// spec sheet.
var intraNodeBusBW = map[string]float64{
	// NVLink 4 (Hopper)
	"H100-SXM": 480,
	"H200-SXM": 480,
	"H100-NVL": 480,
	"H200-NVL": 480,
	// NVLink 5 (Blackwell)
	"B200-SXM":  900,
	"B300-SXM":  900,
	"GB200-NVL": 900,
	"GB300-NVL": 900,
	// NVLink 3 (Ampere)
	"A100-SXM": 300,
	// PCIe Gen5 x16
	"H100-PCIe":    64,
	"RTX-PRO-6000": 64,
	// PCIe Gen4 x16
	"A100-PCIe": 32,
	"L40S-PCIe": 32,
	"L4-PCIe":   32,
}

// busBWTolerance allows for measurement noise and rounding in the bounds.
const busBWTolerance = 1.05

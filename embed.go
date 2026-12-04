// Package torus holds files embedded from the repository root.
package torus

import _ "embed"

// InstallScript is install.sh. The hosted results service imports it and
// serves it at /install.sh, pointed at itself.
//
//go:embed install.sh
var InstallScript []byte

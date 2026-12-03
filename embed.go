// Package torus holds files embedded from the repository root.
package torus

import _ "embed"

// InstallScript is install.sh, served by torus-server at /install.sh.
//
//go:embed install.sh
var InstallScript []byte

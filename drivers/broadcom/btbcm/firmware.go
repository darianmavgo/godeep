package btbcm

import "embed"

// fw/ is filled by tools/omarchy/btfw.sh and otherwise holds only a README.
//
//go:embed fw
var fwFS embed.FS

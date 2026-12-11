//go:build !godeep

// Command goboot is bare metal only (GOOS=godeep, -tags goboot): build it
// with make goboot. On a host, the tool that reads its images is
// `godeep goboot` (tools/goboot).
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "goboot runs on the Mac, not here: make goboot builds bin/goboot/goboot.bin; godeep goboot -info FILE reads one (cmd/goboot/README.md)")
	os.Exit(2)
}

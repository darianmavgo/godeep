//go:build !unix && !godeep

package uictl

import (
	"fmt"
	"os"
)

func Main() {
	fmt.Fprintln(os.Stderr, "uictl: UI link requires a Unix host")
	os.Exit(1)
}

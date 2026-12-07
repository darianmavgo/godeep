//go:build !unix

package ninepd

import (
	"fmt"
	"os"
)

func Main() {
	fmt.Fprintln(os.Stderr, "ninepd: 9P server requires a Unix host")
	os.Exit(1)
}

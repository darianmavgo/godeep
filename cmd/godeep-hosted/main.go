// Command godeep-hosted runs the godeep kernel as an ordinary host process.
// `godeep-hosted gooutside` is the GoOutside peer client and does not boot.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"godeep/board/hosted"
	"godeep/kernel"
	"godeep/pkg/gooutside"
)

func main() {
	// GoOutside is part of this program. Dispatch it before flag.Parse so
	// `godeep-hosted gooutside ...` does not boot the kernel.
	if len(os.Args) > 1 && os.Args[1] == "gooutside" {
		os.Exit(gooutside.CLI(os.Args[2:]))
	}

	headless := flag.Bool("headless", false, "run without opening a GUI window")
	flag.Parse()

	if err := hosted.Run(context.Background(), *headless, kernel.Boot); err != nil {
		fmt.Fprintln(os.Stderr, "godeep:", err)
		os.Exit(1)
	}
}

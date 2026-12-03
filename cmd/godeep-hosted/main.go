// Command godeep-hosted runs the godeep kernel as an ordinary host process.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"godeep/board/hosted"
	"godeep/kernel"
)

func main() {
	headless := flag.Bool("headless", false, "run without opening a GUI window")
	flag.Parse()

	if err := hosted.Run(context.Background(), *headless, kernel.Boot); err != nil {
		fmt.Fprintln(os.Stderr, "godeep:", err)
		os.Exit(1)
	}
}

// Command gotable is GoTable, the host window for browsing a SQLite file.
package main

import (
	"log"
	"os"

	gioapp "gioui.org/app"

	"godeep/apps/gotable/ui/app"
)

func main() {
	var initialPath string
	if len(os.Args) > 1 {
		initialPath = os.Args[1]
	}

	go func() {
		if err := app.Run(initialPath); err != nil {
			log.Fatal(err)
		}
		os.Exit(0)
	}()

	gioapp.Main()
}

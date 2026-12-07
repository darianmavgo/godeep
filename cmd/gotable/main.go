// Command gotable is GoTable, the host window for browsing a SQLite file.
package gotable

import (
	"log"
	"os"

	gioapp "gioui.org/app"

	"godeep/apps/gotable/ui/app"
)

func Main() {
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

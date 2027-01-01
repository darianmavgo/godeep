//go:build !godeep

package winshell

import (
	"context"
	"fmt"
	"os"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	ws "godeep/pkg/winshell"
)

// Main is the `godeep winshell ...` host CLI subcommand entry point.
func Main() {
	var st *settings.Store
	if vol, err := hostdir.OpenUserData(); err == nil {
		st = settings.Open(vol)
	}
	if err := RunWith(context.Background(), ws.Default(), st, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

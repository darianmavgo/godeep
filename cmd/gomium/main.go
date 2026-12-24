// Package gomium is `godeep gomium` and `godeep webterm` on a host: the browser
// without its window, which is in godeep's desktop.
package gomium

import (
	"context"
	"fmt"
	"os"

	"godeep/apps/gomium"
	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func Main() {
	opts, err := gomium.ParseCLIArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if opts.Help {
		fmt.Println(gomium.CLIUsage)
		return
	}
	if opts.AboutModes() {
		if err := gomium.RunModes(context.Background(), opts, hostStore(false), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if !opts.Headless {
		fmt.Fprintln(os.Stderr, "gomium: its window is in godeep's desktop; here use --headless with --dump-dom or --screenshot")
		os.Exit(2)
	}
	err = gomium.RunHeadless(context.Background(), opts, gomium.WebTermEnv{
		Out: os.Stdout,
		Err: os.Stderr,
		ReadFile: func(_ context.Context, path string) ([]byte, error) {
			return os.ReadFile(path)
		},
		Store: hostStore(false),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// hostStore opens this host's godeep.db, unless without is set.
func hostStore(without bool) *settings.Store {
	if without {
		return nil
	}
	vol, err := hostdir.OpenUserData()
	if err != nil {
		return nil
	}
	return settings.Open(vol)
}

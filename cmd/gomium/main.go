// Package gomium is `godeep gomium` and `godeep webterm` on a host: the browser
// without godeep's desktop around it.
package gomium

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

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
	attachable := opts.UserData != "" && !hostdir.Persons(opts.UserData)
	if opts.UserData != "" {
		dir, err := filepath.Abs(opts.UserData)
		if err == nil {
			err = os.Setenv("GODEEP_USER_DATA", dir)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	if opts.Attaches() && !attachable {
		fmt.Fprint(os.Stderr, "\nDevTools remote debugging requires a non-default data directory. Specify this using --user-data-dir.\n")
		opts.DebugPort, opts.DebugPipe = -1, false
	}
	if opts.AboutModes() {
		if err := gomium.RunModes(context.Background(), opts, hostStore(false), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if opts.AboutImport() {
		if err := gomium.RunImport(context.Background(), opts, hostStore(false), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if !opts.Headless || opts.Attaches() && !opts.DumpDOM && opts.Screenshot == "" {
		window(opts)
		return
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

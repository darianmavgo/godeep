package gomium

import (
	"context"
	"fmt"
	"os"

	"godeep/apps/gomium"
)

// WebTermMain runs the pure-Go browser dev-loop terminal (`godeep webterm`).
func WebTermMain() {
	opts, err := gomium.ParseWebTermArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(2)
	}
	fi, _ := os.Stdin.Stat()
	isTTY := fi != nil && (fi.Mode()&os.ModeCharDevice) != 0
	st := hostStore(opts.NoDB)
	err = gomium.RunWebTerm(context.Background(), opts, gomium.WebTermEnv{
		In:  os.Stdin,
		Out: os.Stdout,
		Err: os.Stderr,
		ReadFile: func(_ context.Context, path string) ([]byte, error) {
			return os.ReadFile(path)
		},
		WriteFile: func(path string, data []byte) error {
			return os.WriteFile(path, data, 0o644)
		},
		Store: st,
		TTY:   isTTY,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
}

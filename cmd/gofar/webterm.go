package gofar

import (
	"context"
	"fmt"
	"os"

	"godeep/apps/gofar"
)

// WebTermMain runs the pure-Go browser dev-loop terminal (`godeep webterm`).
func WebTermMain() {
	opts, err := gofar.ParseWebTermArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(2)
	}
	fi, _ := os.Stdin.Stat()
	isTTY := fi != nil && (fi.Mode()&os.ModeCharDevice) != 0
	st := hostStore(opts.NoDB)
	err = gofar.RunWebTerm(context.Background(), opts, gofar.WebTermEnv{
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

//go:build !godeep

// Command macround is the round that brings a commit of main onto the Mac over
// GoOutside: build, test, wait until nobody uses the Mac, back up its
// database, start the commit once, look at it, and keep the logs.
//
//	go build -o bin/macround.exe ./tools/macround
//	bin/macround.exe status
//
// What it refuses: a restart while someone uses the Mac (-now needs the
// owner's own words), an install without a backup that reads well, commands
// on the Mac that change something (exec), typing anywhere but in a terminal,
// and input within 15 minutes after somebody else used the Mac. It deletes
// nothing on the Mac and overwrites nothing in
// godeep-private.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

const usage = `usage: macround COMMAND
  status                         version, unused time so far, windows, last pages
  idle [-for 15m]                wait until nobody has used the Mac for that long
  build COMMIT [HAS...]          export COMMIT, build the Mac image and godeep.exe
  test COMMIT BASE [-run TESTS] [PACKAGE...]
                                 nofakes, vet, and the tests of what differs from BASE
  check [-run TESTS] PACKAGE...   tests of the working tree
  backup NAME                    godeep.db to bin/deploy/backup-NAME, checked
  install COMMIT -backup NAME [-for 15m | -now "the owner's words"]
                                 wait, back up, start COMMIT once, look at it
  restart [-for 15m | -now "the owner's words"]
  gomium [-mode chromium162] [URL]
                                 a Gomium window with the debug log
  do [-quiet 20s] STEP...        key:COMBO type:TEXT click:X,Y wait:2s shot:NAME
                                 (X,Y in the picture's pixels; type only in a terminal)
  exec COMMAND                   a command that only reads
  wasmstop                       try it on the Mac; if it fails, turn it off
  shot NAME                      a picture to bin/deploy/look/NAME.jpg
  watch PART...                  wait for a new page whose address has a PART
  save FOLDER [-m MESSAGE] [-shot] [FILE...]
                                 Gomium's debug log, dmesg and FILEs to
                                 godeep-private/captures/FOLDER, committed and pushed
The Mac is MACROUND_ADDR (default 192.168.4.200:5640).
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "macround:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	root, err := findRoot()
	if err != nil {
		return err
	}
	if err := os.Chdir(root); err != nil {
		return err
	}
	name, args := args[0], args[1:]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	unused := fs.Duration("for", 15*time.Minute, "how long nobody may have used the Mac")
	now := fs.String("now", "", "the owner's own words that allow it at once")
	bak := fs.String("backup", "", "name of the backup")
	mode := fs.String("mode", "chromium162", "Gomium's mode")
	quiet := fs.Duration("quiet", 20*time.Second, "how long nobody may have used the Mac")
	msg := fs.String("m", "", "message of the commit")
	forPlace := fs.Duration("place", time.Hour, "how long to wait for a place for heavy jobs")
	only := fs.String("run", "", "only the tests whose names match")
	withShot := fs.Bool("shot", false, "a picture too")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	need := func(n int) error {
		if len(rest) < n {
			return fmt.Errorf("%s: too few words\n%s", name, usage)
		}
		return nil
	}
	m := &mac{addr: env("MACROUND_ADDR", "192.168.4.200:5640")}
	switch name {
	case "status":
		return m.status(ctx)
	case "idle":
		return m.idle(ctx, *unused)
	case "build":
		if err := need(1); err != nil {
			return err
		}
		leave, err := place(ctx, *forPlace)
		if err != nil {
			return err
		}
		defer leave()
		return build(ctx, rest[0], rest[1:])
	case "test":
		if err := need(2); err != nil {
			return err
		}
		leave, err := place(ctx, *forPlace)
		if err != nil {
			return err
		}
		defer leave()
		return test(ctx, rest[0], rest[1], *only, rest[2:])
	case "check":
		if err := need(1); err != nil {
			return err
		}
		return check(ctx, *only, rest)
	case "backup":
		if err := need(1); err != nil {
			return err
		}
		return m.backup(ctx, rest[0])
	case "install":
		if err := need(1); err != nil {
			return err
		}
		return m.install(ctx, rest[0], *bak, *unused, *now)
	case "restart":
		return m.restart(ctx, *unused, *now)
	case "gomium":
		return m.gomium(ctx, *mode, strings.Join(rest, " "), *quiet)
	case "do":
		if err := need(1); err != nil {
			return err
		}
		return m.do(ctx, rest, *quiet)
	case "exec":
		if err := need(1); err != nil {
			return err
		}
		cmd := strings.Join(rest, " ")
		if err := readsOnly(cmd); err != nil {
			return err
		}
		out, err := m.exec(ctx, cmd)
		os.Stdout.Write(out)
		return err
	case "shot":
		if err := need(1); err != nil {
			return err
		}
		return m.shot(ctx, filepath.Join("bin", "deploy", "look", clean(rest[0])+".jpg"))
	case "wasmstop":
		return m.wasmstop(ctx)
	case "watch":
		if err := need(1); err != nil {
			return err
		}
		return m.watch(ctx, rest)
	case "save":
		if err := need(1); err != nil {
			return err
		}
		return m.save(ctx, rest[0], *msg, *withShot, rest[1:])
	}
	return fmt.Errorf("unknown command %q\n%s", name, usage)
}

// parse lets flags stand between the words too.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return words, nil
		}
		words = append(words, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func env(name, otherwise string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return otherwise
}

func findRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil && strings.HasPrefix(string(b), "module godeep") {
			return d, nil
		}
		up := filepath.Dir(d)
		if up == d {
			return "", fmt.Errorf("not in the godeep repository")
		}
		d = up
	}
}

func say(format string, a ...any) {
	fmt.Println(time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package inproc runs the toolchain's programs (compile, asm, link) as
// functions inside the go command's process. GOOS=godeep has no
// processes, so its go command calls them instead of starting them.
//
// A program that wants this imports the tools' inproc packages
// (cmd/compile/inproc, cmd/asm/inproc, cmd/link/inproc), which register
// here; the go command (cmd/go/internal/work) asks Lookup before it starts
// a tool. The standalone go command imports none of them and starts its
// tools as before.
//
// One tool runs at a time: Run gives it the process's arguments, flags,
// environment, working directory, standard output and error, and turns its
// os.Exit into a status; before each run cmd/internal/reinit returns the
// toolchain's packages to the state of a fresh process.
package inproc

import (
	"flag"
	"fmt"
	"internal/buildcfg"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"cmd/internal/reinit"
)

var (
	toolsMu sync.Mutex
	tools   = map[string]func(){}
)

// Register makes main, a tool's main function, the tool name.
func Register(name string, main func()) {
	toolsMu.Lock()
	tools[name] = main
	toolsMu.Unlock()
}

// Lookup returns the name of the registered tool that path names, when
// path is in toolDir (the go command's tool directory).
func Lookup(toolDir, path string) (name string, ok bool) {
	if filepath.Dir(path) != filepath.Clean(toolDir) {
		return "", false
	}
	name = strings.TrimSuffix(filepath.Base(path), ".exe")
	return name, Registered(name)
}

// Registered reports whether the tool name is registered.
func Registered(name string) bool {
	toolsMu.Lock()
	defer toolsMu.Unlock()
	_, ok := tools[name]
	return ok
}

// runMu: the process has one set of arguments, flags, environment and
// working directory, and the toolchain's packages one state.
var runMu sync.Mutex

// ExitError is the status of a tool that exited non-zero.
type ExitError int

func (e ExitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// Run runs the registered tool name as the program args[0] with
// arguments args[1:], in dir, with env added to the environment, writing
// its standard output and error to out. It returns an ExitError if the
// tool exits with a status other than 0.
func Run(name, dir string, env []string, args []string, out io.Writer) (err error) {
	toolsMu.Lock()
	main, ok := tools[name]
	toolsMu.Unlock()
	if !ok {
		return fmt.Errorf("%s: no such tool in this program", name)
	}
	runMu.Lock()
	defer runMu.Unlock()

	// Standard output and error go to a file: tools write to os.Stdout and
	// os.Stderr directly, and on godeep a file is what every target has.
	f, err := os.CreateTemp("", "inproc-out-")
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()

	if dir != "" && dir != "." {
		prev, err := os.Getwd()
		if err != nil {
			return err
		}
		if err := os.Chdir(dir); err != nil {
			return err
		}
		defer os.Chdir(prev)
	}
	defer setenv(env)()

	prevArgs, prevFlags, prevUsage := os.Args, flag.CommandLine, flag.Usage
	prevStdout, prevStderr, prevHook := os.Stdout, os.Stderr, os.ExitHook
	prevLogOut, prevLogFlags, prevLogPrefix := log.Writer(), log.Flags(), log.Prefix()
	defer func() {
		os.Args, flag.CommandLine, flag.Usage = prevArgs, prevFlags, prevUsage
		os.Stdout, os.Stderr, os.ExitHook = prevStdout, prevStderr, prevHook
		log.SetOutput(prevLogOut)
		log.SetFlags(prevLogFlags)
		log.SetPrefix(prevLogPrefix)
	}()

	os.Args = append([]string(nil), args...)
	flag.CommandLine = flag.NewFlagSet(args[0], flag.ExitOnError)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage of %s:\n", os.Args[0])
		flag.PrintDefaults()
	}
	os.Stdout, os.Stderr = f, f
	log.SetOutput(f)
	log.SetFlags(log.LstdFlags)
	log.SetPrefix("")

	// The tool's packages and internal/buildcfg, which reads the
	// environment, as a fresh process of the tool has them.
	buildcfg.Error = nil
	reinit.Reset(name, "internal/buildcfg")

	// os.Exit from the tool's goroutine or any it started ends that
	// goroutine and the run.
	exited := make(chan int, 1)
	os.ExitHook = func(code int) {
		select {
		case exited <- code:
		default:
		}
		runtime.Goexit()
	}
	done := make(chan any, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- r
			}
		}()
		main()
		done <- nil
	}()
	code := 0
	select {
	case code = <-exited:
	case r := <-done:
		if r != nil {
			fmt.Fprintf(f, "%s: panic: %v\n", filepath.Base(args[0]), r)
			code = 2
		}
	}
	os.Stdout.Sync()
	if _, err := f.Seek(0, io.SeekStart); err == nil {
		io.Copy(out, f)
	}
	if code != 0 {
		return ExitError(code)
	}
	return nil
}

// setenv adds env (KEY=VALUE entries) to the environment and returns a
// function that puts it back.
func setenv(env []string) func() {
	type old struct {
		key, val string
		had      bool
	}
	var olds []old
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		prev, had := os.LookupEnv(k)
		olds = append(olds, old{k, prev, had})
		os.Setenv(k, v)
	}
	return func() {
		for i := len(olds) - 1; i >= 0; i-- {
			if olds[i].had {
				os.Setenv(olds[i].key, olds[i].val)
			} else {
				os.Unsetenv(olds[i].key)
			}
		}
	}
}

// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package inproc runs the go command's tools (compile, asm, link) as
// functions in the calling process, for a program with no processes to
// start them in: the godeep kernel. Pass Tools and a function calling Run
// to cmd/go/invoke.MainTools.
//
// Run gives a tool what a process would: its arguments, a fresh
// flag.CommandLine, its working directory and environment, its standard
// output and error, and its os.Exit as a status. Its packages are reset
// by the tool itself (cmd/internal/fresh), when the program is linked
// with -fresh=$(Fresh). Without -fresh a tool runs correctly only once.
package inproc

import (
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	asm "cmd/asm/invoke"
	compile "cmd/compile/invoke"
	"cmd/internal/fresh"
	link "cmd/link/invoke"
)

// Fresh is the -fresh value for a program using this package.
const Fresh = fresh.GoCommand

// Tools are the tools Run runs.
var Tools = []string{"compile", "asm", "link"}

var mains = map[string]func(){
	"compile": compile.Main,
	"asm":     asm.Main,
	"link":    link.Main,
}

// mu: a process has one set of arguments, flags, working directory,
// environment and standard output, and each tool's packages one state.
var mu sync.Mutex

// ExitError is the status of a tool that exited with one other than 0.
type ExitError int

func (e ExitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// Run runs the tool name as the program args[0] with arguments args[1:],
// in dir (if not ""), with env (KEY=VALUE) added to the environment,
// writing its standard output and error to out. goroutine starts the
// goroutine the tool runs on and reports whether it did (nil: a go
// statement); the godeep kernel starts it in the tool's process.
func Run(name, dir string, env, args []string, out io.Writer, goroutine func(func()) bool) error {
	main, ok := mains[name]
	if !ok {
		return fmt.Errorf("%s: not a tool", name)
	}
	if goroutine == nil {
		goroutine = func(f func()) bool { go f(); return true }
	}
	mu.Lock()
	defer mu.Unlock()

	// Tools write to os.Stdout and os.Stderr: give them a file, which
	// every target has.
	f, err := os.CreateTemp("", "tool-out-")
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
	// GOGC is one setting for the whole program: compile must not raise it for
	// itself, as it does unless GOGC is set (cmd/compile/internal/base,
	// AdjustStartingHeap).
	defer setenv(append(env[:len(env):len(env)], "GOGC=100"))()

	prevArgs, prevFlags, prevUsage := os.Args, flag.CommandLine, flag.Usage
	prevStdout, prevStderr, prevHook := os.Stdout, os.Stderr, os.ExitHook
	prevLog, prevLogFlags, prevLogPrefix := log.Writer(), log.Flags(), log.Prefix()
	defer func() {
		os.Args, flag.CommandLine, flag.Usage = prevArgs, prevFlags, prevUsage
		os.Stdout, os.Stderr, os.ExitHook = prevStdout, prevStderr, prevHook
		log.SetOutput(prevLog)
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

	// os.Exit, from the tool's goroutine or one it started, ends that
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
	ended := make(chan struct{})
	if !goroutine(func() {
		defer close(ended) // after the tool's own deferred calls
		defer func() {
			if r := recover(); r != nil {
				done <- r
			}
		}()
		main()
		done <- nil
	}) {
		return fmt.Errorf("%s: cannot start", name)
	}
	code := 0
	select {
	case code = <-exited:
	case r := <-done:
		if r != nil {
			fmt.Fprintf(f, "%s: panic: %v\n", filepath.Base(args[0]), r)
			code = 2
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err == nil {
		io.Copy(out, f)
	}
	if code != 0 {
		return ExitError(code)
	}
	// Free the tool's memory now, not when the same tool runs next: the last
	// compile of a build would stay through its link. After a failure
	// goroutines of the tool may still be running, so it keeps its state.
	select {
	case <-ended:
		fresh.Stop("cmd/" + name + "/invoke")
	case <-time.After(time.Second): // another goroutine called os.Exit
	}
	return nil
}

// setenv adds env to the environment and returns a function that puts it
// back.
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

// Command godev is godeep's build and dev tool: every target the Makefile
// had, written in Go, so the workflow runs the same on macOS, Linux and
// Windows and needs no shell, awk, sed, dd, mtools, shasum or air. The
// Makefile is a shim that forwards to it (make parallels = godev parallels).
//
//	go run ./cmd/godeep godev help                  the targets
//	go run ./cmd/godeep godev vars                  the variables, their values and where each came from
//	go run ./cmd/godeep godev parallels PD_CPUS=4   a target, with a variable for this run
//	go run ./cmd/godeep godev config set BOARD applem1   a variable kept for every run
//
// Variables come from, first to last: VAR=value arguments, the
// environment (so `make X FOO=1` and FOO=1 godev X both work), the host's
// godeep.db (namespace dev.build: godev config), then the default. Dev keys
// live in godeep.db too (dev.ssh: godev keys). What still runs outside Go
// is only what has no Go replacement: prlctl, diskutil, asahi-bless,
// clang for the UEFI loader (docs/tooling/BuildTool.md).
package godev

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// target is one thing godev does.
type target struct {
	doc  string
	args bool // takes the words after it as its own arguments (godev config set X Y)
	run  func(r *Run, args []string) error
}

var targets = map[string]*target{}

// add registers a target (from init in each file).
func add(name, doc string, run func(r *Run, args []string) error) {
	targets[name] = &target{doc: doc, run: run}
}

// addArgs registers a target that takes arguments.
func addArgs(name, doc string, run func(r *Run, args []string) error) {
	targets[name] = &target{doc: doc, args: true, run: run}
}

// Run is one invocation: the repository, the variables, what already ran.
type Run struct {
	ctx   context.Context
	root  string // the repository (where go.mod says module godeep)
	vars  *Vars
	done  map[string]bool   // targets run so far, with this Run's variables
	goals []string          // the targets named on the command line
	keys  map[string]string // dev SSH keys, once sshKeys has run
}

func Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "godev: %v\n", err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, argv []string) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	if err := os.Chdir(root); err != nil {
		return err
	}
	overrides := map[string]string{}
	var goals []string
	for i, a := range argv {
		if name, val, ok := strings.Cut(a, "="); ok && isVarName(name) {
			overrides[name] = val
			continue
		}
		goals = append(goals, a)
		if len(goals) == 1 && takesArgs(goals) {
			// godev config set NAME VALUE: the rest are its own words
			goals = append(goals, argv[i+1:]...)
			break
		}
	}
	if len(goals) == 0 {
		goals = []string{"help"}
	}
	vars, err := loadVars(ctx, overrides)
	if err != nil {
		return err
	}
	r := &Run{ctx: ctx, root: root, vars: vars, done: map[string]bool{}, goals: goals}
	if t := targets[goals[0]]; t != nil && t.args {
		return r.Do(goals[0], goals[1:]...)
	}
	for _, g := range goals {
		if err := r.Do(g); err != nil {
			return err
		}
	}
	return nil
}

func takesArgs(goals []string) bool {
	if len(goals) == 0 {
		return false
	}
	t := targets[goals[0]]
	return t != nil && t.args
}

// isVarName: VAR=value arguments are upper case (BOARD, PD_CPUS, CGO_ENABLED).
func isVarName(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// repoRoot is the directory up from here whose go.mod is module godeep.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && (strings.HasPrefix(string(b), "module godeep\n") || strings.HasPrefix(string(b), "module godeep\r\n")) {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("not inside the godeep repository")
		}
		dir = up
	}
}

// Do runs target name once per Run (a dependency asked for twice runs once).
func (r *Run) Do(name string, args ...string) error {
	t := targets[name]
	if t == nil {
		return fmt.Errorf("no target %q (godev help lists them)", name)
	}
	if !t.args {
		if r.done[name] {
			return nil
		}
		r.done[name] = true
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if err := t.run(r, args); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Need runs dependencies.
func (r *Run) Need(names ...string) error {
	for _, n := range names {
		if err := r.Do(n); err != nil {
			return err
		}
	}
	return nil
}

// With is a Run with some variables set differently (image BOARD=applem1
// inside everywhere64), and its own record of what ran.
func (r *Run) With(kv ...string) *Run {
	o := map[string]string{}
	for k, v := range r.vars.args {
		o[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		o[kv[i]] = kv[i+1]
	}
	return &Run{ctx: r.ctx, root: r.root, vars: r.vars.with(o), done: map[string]bool{}, goals: r.goals}
}

// V is variable name's value.
func (r *Run) V(name string) string { return r.vars.Get(r, name) }

// On: a flag variable is set (anything but empty and 0).
func (r *Run) On(name string) bool {
	v := r.V(name)
	return v != "" && v != "0"
}

// Path is a repository path in the host's form.
func (r *Run) Path(rel string) string { return filepath.Join(r.root, filepath.FromSlash(rel)) }

// ---- running commands ----

// Cmd runs a program in the repository with this process's stdio,
// echoing it first like make does. env adds variables (KEY=value).
func (r *Run) Cmd(env []string, name string, args ...string) error {
	fmt.Fprintln(os.Stderr, commandLine(env, name, args))
	c := exec.CommandContext(r.ctx, name, args...)
	c.Dir = r.root
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), env...)
	c.WaitDelay = 5 * time.Second
	return c.Run()
}

// Quiet runs a program without echoing it.
func (r *Run) Quiet(env []string, name string, args ...string) error {
	c := exec.CommandContext(r.ctx, name, args...)
	c.Dir = r.root
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), env...)
	return c.Run()
}

// Output runs a program and returns its standard output.
func (r *Run) Output(name string, args ...string) (string, error) {
	c := exec.CommandContext(r.ctx, name, args...)
	c.Dir = r.root
	c.Stderr = os.Stderr
	out, err := c.Output()
	return string(out), err
}

// Go runs the host go command.
func (r *Run) Go(env []string, args ...string) error { return r.Cmd(env, "go", args...) }

func commandLine(env []string, name string, args []string) string {
	var b strings.Builder
	for _, e := range env {
		b.WriteString(e + " ")
	}
	b.WriteString(name)
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t'\"$") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		b.WriteString(" " + a)
	}
	return b.String()
}

// ---- help ----

func init() {
	add("help", "this list", func(r *Run, _ []string) error {
		names := make([]string, 0, len(targets))
		for n := range targets {
			names = append(names, n)
		}
		sort.Strings(names)
		fmt.Println("godev TARGET... [VAR=value...]   (make TARGET works too; godev vars: the variables)")
		for _, n := range names {
			fmt.Printf("  %-26s %s\n", n, targets[n].doc)
		}
		return nil
	})
}

// cmdIn is a command in dir with this environment and no stdio.
func (r *Run) cmdIn(dir, name string, args ...string) *exec.Cmd {
	c := exec.CommandContext(r.ctx, name, args...)
	c.Dir = dir
	c.Env = os.Environ()
	c.WaitDelay = 5 * time.Second
	return c
}

// goPath is the host go command's path.
func goPath() (string, error) { return exec.LookPath("go") }

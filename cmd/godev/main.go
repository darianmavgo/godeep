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
	doc     string
	args    bool   // takes the words after it as its own arguments (godev config set X Y)
	group   string // helpGroups id; empty only for help
	aliasOf string // set when this name is another spelling of a canonical target
	run     func(r *Run, args []string) error
}

var targets = map[string]*target{}

// add registers a canonical target (from init in each file).
func add(name, doc string, run func(r *Run, args []string) error) {
	g := targetGroup[name]
	if g == "" && name != "help" {
		panic("godev target " + name + " has no help group")
	}
	if targets[name] != nil {
		panic("godev target " + name + " registered twice")
	}
	targets[name] = &target{doc: doc, group: g, run: run}
}

// addArgs registers a target that takes arguments.
func addArgs(name, doc string, run func(r *Run, args []string) error) {
	add(name, doc, run)
	targets[name].args = true
}

// alias registers old as another name for the canonical target. Help prints
// it on that target's line. Goals and Do resolve old to the canonical name
// before anything runs, so `make hot` and `make parallels-hot` are one target.
func alias(old, canonical string) {
	t := targets[canonical]
	if t == nil || t.aliasOf != "" {
		panic("alias " + old + " of unknown target " + canonical)
	}
	if targets[old] != nil {
		panic("godev target " + old + " registered twice")
	}
	targets[old] = &target{doc: t.doc, args: t.args, group: t.group, aliasOf: canonical, run: t.run}
}

// canonical is name, or the target it aliases.
func canonical(name string) string {
	if t := targets[name]; t != nil && t.aliasOf != "" {
		return t.aliasOf
	}
	return name
}

// canonicalizeGoals rewrites alias names to the canonical target. The first
// target's own arguments are left as typed (`godev hardware adt`).
func canonicalizeGoals(goals []string) []string {
	if len(goals) == 0 {
		return goals
	}
	out := append([]string(nil), goals...)
	out[0] = canonical(out[0])
	if t := targets[out[0]]; t != nil && t.args {
		return out
	}
	for i := 1; i < len(out); i++ {
		out[i] = canonical(out[i])
	}
	return out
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
	goals = canonicalizeGoals(goals)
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
// An alias runs as its canonical target, so the two share one done entry.
func (r *Run) Do(name string, args ...string) error {
	name = canonical(name)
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
		fmt.Print(helpText())
		return nil
	})
}

// helpText is `godev help`: one line that VAR=0 means off, then the targets
// in helpGroups order. An old name prints as an alias of the canonical one.
func helpText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "godev TARGET... [VAR=value...]   (make TARGET works too; godev vars lists the variables)\n")
	fmt.Fprintf(&b, "VAR=0 turns a flag off.\n")
	aliases := map[string][]string{}
	for n, t := range targets {
		if t.aliasOf != "" {
			aliases[t.aliasOf] = append(aliases[t.aliasOf], n)
		}
	}
	for _, g := range helpGroups {
		fmt.Fprintf(&b, "\n%s\n", g.title)
		var names []string
		for n, t := range targets {
			if t.aliasOf == "" && t.group == g.id {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			doc := targets[n].doc
			if a := aliases[n]; len(a) > 0 {
				sort.Strings(a)
				doc += " (alias: " + strings.Join(a, ", ") + ")"
			}
			fmt.Fprintf(&b, "  %-26s %s\n", n, doc)
		}
	}
	return b.String()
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

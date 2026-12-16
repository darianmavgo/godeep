package sh

import (
	"context"
	"io/fs"
	"slices"
	"strings"

	"godeep/kernel/prog"
	"godeep/kernel/vfs"
)

// completer is the shell's Tab completion (kernel/tty complete.go): the
// first word of a command completes to a command name, a word after
// `enable` to a feature, after `help` to a command, any other word to a
// path (VOLUME:PATH, /Volumes/..., or relative to the current directory).
type completer struct{ env Env }

func (completer) Prompt() string { return prompt }

// prompt is what the shell prints before each line it reads.
const prompt = "godeep$ "

// shellWords are commands the interpreter itself runs, next to builtins.
var shellWords = []string{"cd", "pwd", "echo", "export", "unset", "set", "for", "if", "while", "case", "exit", "true", "false", "test", "read", "shift", "type", "printf"}

func (c completer) Complete(ctx context.Context, before string) (int, []string) {
	start := strings.LastIndexAny(before, " \t|;&()<>") + 1
	word := before[start:]
	head := strings.TrimSpace(before[:start])
	cmdPos := head == "" || strings.ContainsAny(head[len(head)-1:], "|;&(")
	var first string
	if !cmdPos {
		seg := head
		if i := strings.LastIndexAny(seg, "|;&("); i >= 0 {
			seg = seg[i+1:]
		}
		if f := strings.Fields(seg); len(f) > 0 {
			first = f[0]
		}
	}
	var cands []string
	switch {
	case cmdPos, first == "help":
		cands = matching(append(commandNames(), wasmAppNames(ctx, c.env)...), word)
	case first == "enable":
		var names []string
		for _, f := range boardFeatures(c.env) {
			names = append(names, f.Name())
		}
		cands = matching(names, word)
	default:
		cands = c.paths(ctx, word)
	}
	slices.Sort(cands)
	return start, slices.Compact(cands)
}

func matching(names []string, prefix string) []string {
	var out []string
	for _, n := range names {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	return out
}

func commandNames() []string {
	names := append([]string(nil), shellWords...)
	for n := range builtins {
		names = append(names, n)
	}
	for _, p := range prog.All() { // coreutils and the other programs
		names = append(names, p.Name)
	}
	return names
}

// cwd is the shell's current directory (what cd last set).
func (c completer) cwd() string {
	if c.env.Sh != nil {
		c.env.Sh.mu.Lock()
		r := c.env.Sh.runner
		c.env.Sh.mu.Unlock()
		if r != nil && r.Dir != "" {
			return r.Dir
		}
	}
	if c.env.Cwd != "" {
		return c.env.Cwd
	}
	return "/"
}

// paths completes a file name: the entries of the directory word names
// (up to its last "/" or ":") that start with the rest of it.
func (c completer) paths(ctx context.Context, word string) []string {
	if c.env.FS == nil {
		return nil
	}
	dir, base := "", word
	if i := strings.LastIndexAny(word, "/:"); i >= 0 {
		dir, base = word[:i+1], word[i+1:]
	}
	env := c.env
	env.Cwd = c.cwd()
	target := dir
	switch {
	case target == "":
		target = "."
	case strings.HasSuffix(target, ":"):
		target += "."
	}
	vol, rel, isRoot, err := resolveShellPath(env, target)
	if err != nil {
		return nil
	}
	var out []string
	if isRoot {
		inVolumes := isVolumesDir(env.Cwd, target)
		if !inVolumes && strings.HasPrefix("Volumes", base) {
			out = append(out, dir+"Volumes/")
		}
		for _, n := range env.FS.Names(ctx) {
			if (inVolumes || vfs.IsRootVolume(n)) && strings.HasPrefix(n, base) {
				out = append(out, dir+n+"/")
			}
		}
		return out
	}
	v, err := env.FS.Open(ctx, vol)
	if err != nil {
		return nil
	}
	ents, err := fs.ReadDir(v, rel)
	if err != nil {
		return nil
	}
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), base) || strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(base, ".") {
			continue
		}
		n := dir + e.Name()
		if e.IsDir() {
			n += "/"
		}
		out = append(out, n)
	}
	return out
}

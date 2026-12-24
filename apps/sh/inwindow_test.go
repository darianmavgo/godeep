package sh

import (
	"context"
	"io"
	"strings"
	"testing"

	"gioui.org/widget/material"

	"godeep/fs/memfs"
	"godeep/kernel/proc"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
)

// Typed at a terminal of the desktop, a command with a window opens it; its
// output in a pipe or a file is text.
func TestWindowFromATerminal(t *testing.T) {
	ctx := context.Background()
	ns, ram := vfs.New(ctx, nil), memfs.New("ram")
	ns.Mount("ram", ram)
	if err := ram.WriteFile("a.db", []byte("not one")); err != nil {
		t.Fatal(err)
	}
	var opened []string
	p := &proc.Proc{}
	env := Env{FS: ns, Sh: NewState(), Cwd: "/ram", TTY: tty.NewFor(p, make(chan byte), io.Discard, false)}
	env.OpenGio = func(_ context.Context, name string, _ func(*material.Theme, func()) GioApp) error {
		opened = append(opened, name)
		return nil
	}
	for line, want := range map[string]string{
		"sqliter /ram/a.db":          "Sqliter",
		"gotable /ram/a.db":          "Sqliter",
		"open /ram/a.db":             "Sqliter",
		"gomium --gui /ram/a.db":     "Sqliter",
		"gomium https://example.com": "Gomium",
		"edit /ram/a.txt":            "Edit",
		"sqliter /ram/a.db > /ram/o": "",
		"sqliter /ram/a.db | cat":    "",
		"about -text":                "",
	} {
		opened = nil
		_ = runLine(ctx, env, nil, line)
		if got := strings.Join(opened, ","); got != want && !(want == "Edit" && len(opened) == 1) {
			t.Errorf("%s: opened %q, want %q", line, got, want)
		}
	}
}

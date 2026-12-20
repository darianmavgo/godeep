package sh

import (
	"context"
	"errors"
	"io/fs"
	"path"

	"gioui.org/widget/material"

	"godeep/apps/edit"
	"godeep/kernel/proc"
)

func init() {
	builtins["edit-gui"] = builtin{
		"edit-gui [PATH]: open PATH in the desktop Gio code/notes editor (line numbers, syntax highlight, Cmd+S save)",
		editGuiCmd,
	}
	if prev, ok := builtins["edit"]; ok {
		termEdit := prev.run
		builtins["edit"] = builtin{
			"edit [-t] [PATH]: code/notes editor (desktop Gio window when in desktop, or -t / SSH / serial for terminal editor)",
			func(ctx context.Context, env Env, pr *proc.Proc, args []string) error {
				if len(args) > 0 && (args[0] == "-t" || args[0] == "--tty") {
					return termEdit(ctx, env, pr, args[1:])
				}
				if env.OpenGio != nil && env.In == nil && env.Out == nil && len(args) <= 1 {
					return editGuiCmd(ctx, env, pr, args)
				}
				return termEdit(ctx, env, pr, args)
			},
		}
	}
}

// newEditGioApp constructs the desktop GioApp factory for the code/notes
// editor, wired to env's VFS for reading and saving filePath.
func newEditGioApp(env Env, filePath string) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		return edit.NewGioApp(th, edit.GioOptions{
			ReadFile: func(p string) ([]byte, error) {
				fsys, rel, err := openPath(context.Background(), env, p)
				if err != nil {
					return nil, err
				}
				return fs.ReadFile(fsys, rel)
			},
			WriteFile: func(p string, data []byte) error {
				w, rel, err := writable(context.Background(), env, p)
				if err != nil {
					return err
				}
				return w.WriteFile(rel, data)
			},
			Close: close,
		}, filePath)
	}
}

func editGuiCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.OpenGio == nil {
		return errNeedsDesktop("edit-gui")
	}
	if len(args) > 1 {
		return errors.New("usage: edit-gui [PATH]")
	}
	filePath := ""
	title := "Editor"
	if len(args) == 1 && args[0] != "" {
		filePath = args[0]
		title = "Edit · " + path.Base(filePath)
	}
	return env.OpenGio(ctx, title, newEditGioApp(env, filePath))
}

package sh

import (
	"context"
	"io/fs"
	"path"
	"strings"

	"gioui.org/widget/material"

	"godeep/apps/edit"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

func init() {
	builtins["edit-gui"] = builtin{
		"edit-gui [PATH...]: open PATH(s) in the desktop Gio IDE editor (tabs, undo/redo, find, gofmt, Cmd+P quick-open)",
		editGuiCmd,
	}
	if prev, ok := builtins["edit"]; ok {
		termEdit := prev.run
		builtins["edit"] = builtin{
			"edit [-t] [PATH...]: code/notes editor (desktop Gio window when in desktop, or -t / SSH / serial for terminal editor)",
			func(ctx context.Context, env Env, pr *proc.Proc, args []string) error {
				if len(args) > 0 && (args[0] == "-t" || args[0] == "--tty") {
					return termEdit(ctx, env, pr, args[1:])
				}
				if env.OpenGio != nil && env.In == nil && env.Out == nil {
					return editGuiCmd(ctx, env, pr, args)
				}
				return termEdit(ctx, env, pr, args)
			},
		}
	}
}

// newEditGioApp constructs the desktop GioApp factory for the IDE editor,
// wired to env's VFS for reading, saving, and walking files for Quick-Open
// and the collapsible file browser.
func newEditGioApp(env Env, filePaths ...string) func(*material.Theme, func()) GioApp {
	rootDir := env.Cwd
	for _, p := range filePaths {
		if p != "" {
			if vol, rel, isRoot, err := resolveShellPath(env, p); err == nil && !isRoot {
				full := vfs.FormatPath(vol, rel)
				if d := path.Dir(full); d != "" && d != "." {
					rootDir = d
					break
				}
			}
		}
	}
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
			ListFiles: func(dir string) ([]string, error) {
				return listVFSFiles(context.Background(), env, dir, 500)
			},
			RootDir: rootDir,
			Close:   close,
		}, filePaths...)
	}
}

func listVFSFiles(ctx context.Context, env Env, dir string, limit int) ([]string, error) {
	if env.FS == nil {
		return nil, nil
	}
	target := strings.TrimSpace(dir)
	if target == "" {
		target = env.Cwd
	}
	if target == "" {
		target = "/ram"
	}
	vol, rel, isRoot, err := resolveShellPath(env, target)
	if err != nil || isRoot {
		return nil, err
	}
	fsys, err := env.FS.Open(ctx, vol)
	if err != nil {
		return nil, err
	}
	var out []string
	walkErr := fs.WalkDir(fsys, rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "bin" || name == "vendor" {
				return fs.SkipDir
			}
			return nil
		}
		out = append(out, vfs.FormatPath(vol, p))
		if limit > 0 && len(out) >= limit {
			return fs.SkipAll
		}
		return nil
	})
	return out, walkErr
}

func editGuiCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.OpenGio == nil {
		return errNeedsDesktop("edit-gui")
	}
	title := "Editor"
	if len(args) >= 1 && args[0] != "" {
		title = "Edit · " + path.Base(args[0])
	}
	return env.OpenGio(ctx, title, newEditGioApp(env, args...))
}

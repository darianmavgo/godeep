package sh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"godeep/apps/sqliter"
	"godeep/kernel/vfs"
)

// What the Files window, the search and drops into terminals do with
// files, apart from how they look.

// shQuote is s as one word of a shell line.
func shQuote(s string) string {
	plain := s != ""
	for _, c := range s {
		plain = plain && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-+:@%", c))
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// openPath opens a file with the program for its kind, a directory in a
// Files window.
func (dk *desktop) openPath(ctx context.Context, p string, dir bool) {
	if dir {
		dk.openFiles(ctx, p)
		return
	}
	switch ext := strings.ToLower(path.Ext(p)); {
	case ext == ".html" || ext == ".htm":
		dk.openGoFar(ctx, p)
	case sqliter.IsFile(p):
		dk.openSqliter(ctx, p)
	case mediaKind(p) == "audio" || mediaKind(p) == "video":
		dk.openApp(ctx, 0, "player "+shQuote(p))
	case isPicture(p):
		dk.openFiles(ctx, p) // its folder, with the picture shown
	default:
		dk.openApp(ctx, 0, "edit "+shQuote(p))
	}
}

func isPicture(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

// place puts the file or directory from into the directory dir: moved if
// both are on one volume, copied if not or if asked (as the Finder does).
// It returns the new path.
func place(ctx context.Context, env Env, from, dir string, copyIt bool) (string, error) {
	fv, frel, froot, err := resolveShellPath(env, from)
	if err != nil {
		return "", err
	}
	tv, trel, troot, err := resolveShellPath(env, dir)
	if err != nil {
		return "", err
	}
	if froot || troot || frel == "." {
		return "", fmt.Errorf("%s can't go there", from)
	}
	w, _, err := writable(ctx, env, dir)
	if err != nil {
		return "", err
	}
	same := fv == tv
	if same && (trel == frel || strings.HasPrefix(trel+"/", frel+"/")) {
		return "", fmt.Errorf("%s can't go into itself", path.Base(frel))
	}
	if same && !copyIt && path.Dir(frel) == trel {
		return from, nil // there already
	}
	to, err := freeName(w, path.Join(trel, path.Base(frel)))
	if err != nil {
		return "", err
	}
	if same && !copyIt {
		return vfs.FormatPath(tv, to), w.Rename(frel, to)
	}
	src, err := env.FS.Open(ctx, fv)
	if err != nil {
		return "", err
	}
	e, err := entry(src, frel)
	if err != nil {
		return "", err
	}
	if err := copyTree(ctx, src, frel, e, w, to); err != nil {
		_ = removeAll(context.WithoutCancel(ctx), w, to) // no half copies; from is whole
		return "", err
	}
	return vfs.FormatPath(tv, to), nil
}

// copyTree copies one entry, a directory with all in it. What is neither a
// file nor a directory (a symbolic link) is left out.
func copyTree(ctx context.Context, src fs.FS, from string, e fs.DirEntry, w vfs.Writable, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case e.IsDir():
		if err := w.Mkdir(to); err != nil {
			return err
		}
		ents, err := fs.ReadDir(src, from)
		if err != nil {
			return err
		}
		for _, k := range ents {
			if err := copyTree(ctx, src, from+"/"+k.Name(), k, w, to+"/"+k.Name()); err != nil {
				return err
			}
		}
		return nil
	case !e.Type().IsRegular():
		return nil
	}
	r, err := src.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	out, err := w.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, ctxReader{ctx, r})
	return errors.Join(err, out.Close())
}

// renamePath gives a file or directory another name in its directory.
func renamePath(ctx context.Context, env Env, p, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return "", fmt.Errorf("%q can't be a name", name)
	}
	vol, rel, root, err := resolveShellPath(env, p)
	if err != nil {
		return "", err
	}
	w, _, err := writable(ctx, env, p)
	if err != nil {
		return "", err
	}
	if root || rel == "." {
		return "", errors.New("a volume can't be renamed here")
	}
	to := path.Join(path.Dir(rel), name)
	if to == rel {
		return p, nil
	}
	if _, err := entry(w, to); err == nil && !strings.EqualFold(to, rel) {
		return "", fmt.Errorf("there is a %s already", name)
	}
	return vfs.FormatPath(vol, to), w.Rename(rel, to)
}

// newFolder makes an empty directory in dir and returns its path.
func newFolder(ctx context.Context, env Env, dir string) (string, error) {
	vol, rel, _, err := resolveShellPath(env, dir)
	if err != nil {
		return "", err
	}
	w, _, err := writable(ctx, env, dir)
	if err != nil {
		return "", err
	}
	name, err := freeName(w, path.Join(rel, "New Folder"))
	if err != nil {
		return "", err
	}
	return vfs.FormatPath(vol, name), w.Mkdir(name)
}

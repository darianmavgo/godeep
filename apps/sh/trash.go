package sh

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

// The trash: a trashed file moves to .Trash at the top of its own volume
// (a rename, so nothing is copied), and godeep.db's table trash remembers
// where it was. rm still removes at once.

const trashDir = ".Trash"

func init() {
	builtins["trash"] = builtin{"trash PATH... | ls | restore N | empty: move files and directories to the trash, list it, put one back where it was, or delete what is in it for good", trashCmd}
}

func trashCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: trash PATH... | ls | restore N | empty")
	}
	switch {
	case args[0] == "ls" && len(args) == 1:
		all, err := trashed(ctx, env)
		if err != nil {
			return err
		}
		if len(all) == 0 {
			fmt.Fprintln(env.out(), "the trash is empty")
			return nil
		}
		w := table(env.out())
		for i, t := range all {
			fmt.Fprintf(w, "%d\t%s\t%s\t%s\n", i+1, t.Trashed.In(deskZone()).Format("2006-01-02 15:04"), size(t.Size), vfs.FormatPath(t.Volume, t.Path))
		}
		return w.Flush()
	case args[0] == "empty" && len(args) == 1:
		n, err := emptyTrash(ctx, env)
		fmt.Fprintf(env.out(), "deleted %d\n", n)
		return err
	case args[0] == "restore" && len(args) == 2:
		all, err := trashed(ctx, env)
		if err != nil {
			return err
		}
		i, err := strconv.Atoi(args[1])
		if err != nil || i < 1 || i > len(all) {
			return fmt.Errorf("trash: no number %s (see trash ls)", args[1])
		}
		to, err := restoreTrash(ctx, env, all[i-1])
		if err == nil {
			fmt.Fprintln(env.out(), to)
		}
		return err
	}
	for _, a := range args {
		if err := trashPath(ctx, env, a); err != nil {
			return err
		}
	}
	return nil
}

// trashPath moves one file or directory to the trash.
func trashPath(ctx context.Context, env Env, arg string) error {
	vol, rel, root, err := resolveShellPath(env, arg)
	if err != nil {
		return err
	}
	w, _, err := writable(ctx, env, arg)
	if err != nil {
		return err
	}
	if root || rel == "." || rel == trashDir {
		return fmt.Errorf("%s can't go to the trash", arg)
	}
	if strings.HasPrefix(rel, trashDir+"/") {
		return fmt.Errorf("%s is in the trash", arg)
	}
	e, err := entry(w, rel)
	if err != nil {
		return err
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if _, err := fs.Stat(w, trashDir); err != nil {
		if err := w.Mkdir(trashDir); err != nil {
			return err
		}
	}
	now := wallNow(env)()
	stored, err := freeName(w, trashDir+"/"+path.Base(rel))
	if err != nil {
		return err
	}
	if err := w.Rename(rel, stored); err != nil {
		return err
	}
	t := settings.Trashed{Volume: vol, Path: rel, Stored: stored, Dir: e.IsDir(), Trashed: now}
	if fi, err := e.Info(); err == nil && !e.IsDir() {
		t.Size = fi.Size()
	}
	if _, err := st.AddTrash(ctx, t); err != nil {
		if back := w.Rename(stored, rel); back != nil {
			return fmt.Errorf("%w; the file is now %s", err, vfs.FormatPath(vol, stored))
		}
		return err
	}
	return nil
}

// freeName is name, or name with a number before its extension if it is
// taken: "a 2.txt".
func freeName(f fs.FS, name string) (string, error) {
	ents, err := fs.ReadDir(f, path.Dir(name))
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, e := range ents {
		taken[strings.ToLower(e.Name())] = true // FAT's names ignore case
	}
	dir, base := path.Split(name)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" { // .profile is no extension
		stem, ext = base, ""
	}
	for n := 2; taken[strings.ToLower(base)]; n++ {
		base = fmt.Sprintf("%s %d%s", stem, n, ext)
	}
	return dir + base, nil
}

// trashed lists the trash, newest first, and forgets what is no longer on
// its volume. What is on a volume that isn't here now stays.
func trashed(ctx context.Context, env Env) ([]settings.Trashed, error) {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return nil, err
	}
	all, err := st.Trash(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, t := range all {
		if v, err := env.FS.Open(ctx, t.Volume); err == nil {
			if _, err := entry(v, t.Stored); errors.Is(err, fs.ErrNotExist) {
				_ = st.ForgetTrash(ctx, t.ID)
				continue
			}
		}
		out = append(out, t)
	}
	return out, nil
}

func trashVolume(ctx context.Context, env Env, t settings.Trashed) (vfs.Writable, error) {
	v, err := env.FS.Open(ctx, t.Volume)
	if err != nil {
		return nil, err
	}
	if !vfs.IsWritable(v) {
		return nil, fmt.Errorf("%s: %w", vfs.MountPoint(t.Volume), vfs.ErrReadOnly)
	}
	return v.(vfs.Writable), nil
}

// restoreTrash puts t back where it was, making its directories again if
// they are gone, under a free name if its own is taken. It returns the path.
func restoreTrash(ctx context.Context, env Env, t settings.Trashed) (string, error) {
	w, err := trashVolume(ctx, env, t)
	if err != nil {
		return "", err
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return "", err
	}
	if err := makeDirs(w, path.Dir(t.Path)); err != nil {
		return "", err
	}
	to, err := freeName(w, t.Path)
	if err != nil {
		return "", err
	}
	if err := w.Rename(t.Stored, to); err != nil {
		return "", err
	}
	return vfs.FormatPath(t.Volume, to), st.ForgetTrash(ctx, t.ID)
}

func makeDirs(w vfs.Writable, dir string) error {
	if dir == "." || dir == "/" || dir == "" {
		return nil
	}
	if fi, err := fs.Stat(w, dir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s is a file", dir)
		}
		return nil
	}
	if err := makeDirs(w, path.Dir(dir)); err != nil {
		return err
	}
	return w.Mkdir(dir)
}

// emptyTrash deletes everything in the trash for good.
func emptyTrash(ctx context.Context, env Env) (int, error) {
	all, err := trashed(ctx, env)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, t := range all {
		if err := deleteTrash(ctx, env, t); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

func deleteTrash(ctx context.Context, env Env, t settings.Trashed) error {
	w, err := trashVolume(ctx, env, t)
	if err != nil {
		return err
	}
	if err := removeAll(ctx, w, t.Stored); err != nil {
		return err
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	return st.ForgetTrash(ctx, t.ID)
}

// entry is name as its directory lists it: a symbolic link is the link, not
// what it points to (fs.Stat follows it).
func entry(f fs.FS, name string) (fs.DirEntry, error) {
	ents, err := fs.ReadDir(f, path.Dir(name))
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if e.Name() == path.Base(name) {
			return e, nil
		}
	}
	return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
}

// removeAll deletes name and, if it is a directory, all in it. It never
// goes through a symbolic link.
func removeAll(ctx context.Context, w vfs.Writable, name string) error {
	e, err := entry(w, name)
	if err != nil {
		return err
	}
	return removeTree(ctx, w, name, e.IsDir())
}

func removeTree(ctx context.Context, w vfs.Writable, name string, dir bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir {
		ents, err := fs.ReadDir(w, name)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if err := removeTree(ctx, w, name+"/"+e.Name(), e.IsDir()); err != nil {
				return err
			}
		}
	}
	return w.Remove(name)
}

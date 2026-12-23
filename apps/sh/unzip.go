package sh

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
)

const unzipUsage = "usage: unzip [-l] [-o] FILE.zip [-d DIR]"

type unzipOpts struct {
	list, overwrite bool
	file, dir       string
}

// parseUnzip reads the arguments. dir is "." unless -d gives one.
func parseUnzip(args []string) (unzipOpts, error) {
	opts := unzipOpts{dir: "."}
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "-l":
			opts.list = true
		case arg == "-o":
			opts.overwrite = true
		case arg == "-d" && i+1 < len(args):
			i++
			opts.dir = args[i]
		case arg == "" || arg[0] == '-' || opts.file != "":
			return opts, errors.New(unzipUsage)
		default:
			opts.file = arg
		}
	}
	if opts.file == "" {
		return opts, errors.New(unzipUsage)
	}
	return opts, nil
}

// checkEntries refuses the archive if any entry is unsafe, or if a file it
// would write exists in w under dir and overwrite is false (fs.ErrExist).
func checkEntries(files []*zip.File, w vfs.Writable, dir string, overwrite bool) error {
	for _, f := range files {
		if !fs.ValidPath(strings.TrimSuffix(f.Name, "/")) || strings.ContainsAny(f.Name, `\:`) {
			return fmt.Errorf("unsafe path in archive: %q", f.Name)
		}
		if !f.Mode().IsRegular() && !f.Mode().IsDir() {
			return fmt.Errorf("%q in archive is not a file or folder", f.Name)
		}
	}
	if overwrite {
		return nil
	}
	for _, f := range files {
		if f.Mode().IsDir() {
			continue
		}
		if _, err := fs.Stat(w, path.Join(dir, f.Name)); err == nil {
			return fmt.Errorf("%s: %w (use -o to overwrite)", f.Name, fs.ErrExist)
		}
	}
	return nil
}

// extractEntry writes one file to name in w. A file that fails part way is removed.
func extractEntry(ctx context.Context, f *zip.File, w vfs.Writable, name string) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	out, err := w.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, ctxReader{ctx, r})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = w.Remove(name)
		return fmt.Errorf("%s: %w", f.Name, err)
	}
	return nil
}

// unzip extracts a zip archive.
func unzip(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	o, err := parseUnzip(args)
	if err != nil {
		return err
	}
	src, name, err := openPath(ctx, env, o.file)
	if err != nil {
		return err
	}
	zf, err := src.Open(name)
	if err != nil {
		return err
	}
	defer zf.Close()
	st, err := zf.Stat()
	if err != nil {
		return err
	}
	size := st.Size()
	ra, ok := zf.(io.ReaderAt)
	if !ok {
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		ra, size = bytes.NewReader(data), int64(len(data))
	}
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return fmt.Errorf("%s: %w", o.file, err)
	}

	if o.list {
		for _, f := range zr.File {
			fmt.Fprintf(env.out(), "%10d  %s\n", f.UncompressedSize64, f.Name)
		}
		return nil
	}

	w, dir, err := writable(ctx, env, o.dir)
	if err != nil {
		return err
	}
	if err := checkEntries(zr.File, w, dir, o.overwrite); err != nil {
		return err
	}
	if err := mkdirParents(ctx, w, dir, nil); err != nil {
		return err
	}
	for _, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := path.Join(dir, f.Name)
		if f.Mode().IsDir() {
			if err := mkdirParents(ctx, w, target, nil); err != nil {
				return err
			}
			continue
		}
		if err := mkdirParents(ctx, w, path.Dir(target), nil); err != nil {
			return err
		}
		if err := extractEntry(ctx, f, w, target); err != nil {
			return err
		}
	}
	return nil
}

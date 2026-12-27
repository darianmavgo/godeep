package coreutils

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
)

func init() {
	prog.Register(prog.Program{Name: "find", Usage: "find [PATH...] [-name GLOB] [-type f|d]: search VFS hierarchy", Main: findProg})
	prog.Register(prog.Program{Name: "zip", Usage: "zip [-r] ARCHIVE.zip PATH...: create a zip archive", Main: zipProg})
	prog.Register(prog.Program{Name: "tar", Usage: "tar (-c|-x|-t) [-z] [-v] [-f ARCHIVE] [PATH...]: create, extract, or list tar archives", Main: tarProg})
}

func joinDisplayPath(base, name string) string {
	if strings.HasSuffix(base, ":") {
		return base + name
	}
	return path.Join(base, name)
}

func joinRelPath(rel, name string) string {
	if rel == "." || rel == "" {
		return name
	}
	return path.Join(rel, name)
}

func mkdirAllVFS(w vfs.Writable, rel string) error {
	rel = path.Clean(rel)
	if rel == "." || rel == "" || rel == "/" {
		return nil
	}
	parts := strings.Split(rel, "/")
	cur := ""
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		if info, err := fs.Stat(w, cur); err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%s: not a directory", cur)
			}
			continue
		}
		if err := w.Mkdir(cur); err != nil {
			return err
		}
	}
	return nil
}

// --- find ---

func findProg(ctx context.Context, p *proc.Proc) error {
	var paths []string
	var nameGlob string
	var typeFilter string

	args := p.Args
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-name":
			if i+1 >= len(args) {
				return errors.New("find: -name requires a pattern")
			}
			i++
			nameGlob = args[i]
		case "-type":
			if i+1 >= len(args) {
				return errors.New("find: -type requires f or d")
			}
			i++
			typeFilter = args[i]
			if typeFilter != "f" && typeFilter != "d" {
				return fmt.Errorf("find: invalid -type %q (want f or d)", typeFilter)
			}
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("find: unknown option %s", args[i])
			}
			paths = append(paths, args[i])
		}
	}

	if len(paths) == 0 {
		dir := p.Dir
		if dir == "" {
			dir = "/"
		}
		paths = []string{dir}
	}

	if nameGlob != "" {
		if _, err := path.Match(nameGlob, "test"); err != nil {
			return fmt.Errorf("find: bad pattern %q: %w", nameGlob, err)
		}
	}

	w := bufio.NewWriter(p.Stdout)
	var walk func(vol vfs.Volume, rel, display string) error
	walk = func(vol vfs.Volume, rel, display string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := fs.Stat(vol, rel)
		if err != nil {
			return err
		}

		matched := true
		if typeFilter == "f" && info.IsDir() {
			matched = false
		}
		if typeFilter == "d" && !info.IsDir() {
			matched = false
		}
		if matched && nameGlob != "" {
			base := path.Base(display)
			if idx := strings.LastIndex(base, ":"); idx >= 0 {
				base = base[idx+1:]
			}
			ok, err := path.Match(nameGlob, base)
			if err != nil {
				return err
			}
			matched = ok
		}
		if matched {
			if _, err := fmt.Fprintln(w, display); err != nil {
				return err
			}
		}

		if !info.IsDir() {
			return nil
		}
		entries, err := fs.ReadDir(vol, rel)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := walk(vol, joinRelPath(rel, e.Name()), joinDisplayPath(display, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	for _, target := range paths {
		vol, rel, err := resolveVFSPath(ctx, p.Dir, target)
		if err != nil {
			_ = w.Flush()
			return err
		}
		if err := walk(vol, rel, target); err != nil {
			_ = w.Flush()
			return err
		}
	}
	return w.Flush()
}

// --- zip ---

func zipProg(ctx context.Context, p *proc.Proc) error {
	recursive := false
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 'r':
				recursive = true
			default:
				return fmt.Errorf("zip: unknown flag -%c", arg[i])
			}
		}
	}
	if len(args) < 2 {
		return errors.New("usage: zip [-r] ARCHIVE.zip PATH...")
	}

	archivePath := args[0]
	sources := args[1:]

	outVol, outRel, err := resolveVFSPath(ctx, p.Dir, archivePath)
	if err != nil {
		return err
	}
	if !vfs.IsWritable(outVol) {
		return fmt.Errorf("%s: %w", archivePath, vfs.ErrReadOnly)
	}
	outFile, err := outVol.(vfs.Writable).Create(outRel)
	if err != nil {
		return err
	}

	zw := zip.NewWriter(outFile)
	var addPath func(vol vfs.Volume, rel, arcName string) error
	addPath = func(vol vfs.Volume, rel, arcName string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := fs.Stat(vol, rel)
		if err != nil {
			return err
		}
		cleanArc := strings.TrimPrefix(path.Clean(arcName), "/")
		if cleanArc == "." || cleanArc == "" {
			cleanArc = info.Name()
		}
		if info.IsDir() {
			if !recursive {
				return fmt.Errorf("zip: %s is a directory (use -r)", arcName)
			}
			if _, err := zw.Create(cleanArc + "/"); err != nil {
				return err
			}
			entries, err := fs.ReadDir(vol, rel)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := addPath(vol, joinRelPath(rel, e.Name()), path.Join(cleanArc, e.Name())); err != nil {
					return err
				}
			}
			return nil
		}

		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = cleanArc
		hdr.Method = zip.Deflate
		ew, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		fp, err := vol.Open(rel)
		if err != nil {
			return err
		}
		_, cerr := io.Copy(ew, fp)
		_ = fp.Close()
		return cerr
	}

	for _, src := range sources {
		vol, rel, err := resolveVFSPath(ctx, p.Dir, src)
		if err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return err
		}
		arcName := src
		if idx := strings.Index(arcName, ":"); idx >= 0 {
			arcName = arcName[idx+1:]
		}
		if err := addPath(vol, rel, arcName); err != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return err
		}
	}

	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		return err
	}
	return outFile.Close()
}

// --- tar ---

func tarProg(ctx context.Context, p *proc.Proc) error {
	var mode byte // 'c', 'x', 't'
	var useGzip, verbose bool
	var archivePath string

	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch c := arg[i]; c {
			case 'c', 'x', 't':
				if mode != 0 && mode != c {
					return errors.New("tar: specify only one of -c, -x, -t")
				}
				mode = c
			case 'z':
				useGzip = true
			case 'v':
				verbose = true
			case 'f':
				if i+1 < len(arg) {
					archivePath = arg[i+1:]
					i = len(arg)
				} else if len(args) > 0 {
					archivePath = args[0]
					args = args[1:]
				} else {
					return errors.New("tar: option -f requires an argument")
				}
			default:
				return fmt.Errorf("tar: unknown flag -%c", c)
			}
		}
	}

	if mode == 0 {
		return errors.New("usage: tar (-c|-x|-t) [-z] [-v] [-f ARCHIVE] [PATH...]")
	}

	switch mode {
	case 'c':
		return tarCreate(ctx, p, archivePath, useGzip, verbose, args)
	case 't':
		return tarList(ctx, p, archivePath, useGzip)
	case 'x':
		return tarExtract(ctx, p, archivePath, useGzip, verbose)
	default:
		return errors.New("usage: tar (-c|-x|-t) [-z] [-v] [-f ARCHIVE] [PATH...]")
	}
}

func tarCreate(ctx context.Context, p *proc.Proc, archivePath string, useGzip, verbose bool, sources []string) error {
	if len(sources) == 0 {
		return errors.New("tar: -c requires at least one PATH")
	}

	var out io.Writer = p.Stdout
	var closer io.Closer
	if archivePath != "" && archivePath != "-" {
		vol, rel, err := resolveVFSPath(ctx, p.Dir, archivePath)
		if err != nil {
			return err
		}
		if !vfs.IsWritable(vol) {
			return fmt.Errorf("%s: %w", archivePath, vfs.ErrReadOnly)
		}
		f, err := vol.(vfs.Writable).Create(rel)
		if err != nil {
			return err
		}
		out = f
		closer = f
	}

	var gw *gzip.Writer
	if useGzip {
		gw = gzip.NewWriter(out)
		out = gw
	}
	tw := tar.NewWriter(out)

	cleanup := func(err error) error {
		_ = tw.Close()
		if gw != nil {
			_ = gw.Close()
		}
		if closer != nil {
			_ = closer.Close()
		}
		return err
	}

	var addPath func(vol vfs.Volume, rel, arcName string) error
	addPath = func(vol vfs.Volume, rel, arcName string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := fs.Stat(vol, rel)
		if err != nil {
			return err
		}
		cleanArc := strings.TrimPrefix(path.Clean(arcName), "/")
		if cleanArc == "." || cleanArc == "" {
			cleanArc = info.Name()
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		if info.IsDir() {
			hdr.Name = cleanArc + "/"
		} else {
			hdr.Name = cleanArc
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if verbose && archivePath != "" && archivePath != "-" {
			fmt.Fprintln(p.Stdout, hdr.Name)
		}
		if info.IsDir() {
			entries, err := fs.ReadDir(vol, rel)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if err := addPath(vol, joinRelPath(rel, e.Name()), path.Join(cleanArc, e.Name())); err != nil {
					return err
				}
			}
			return nil
		}
		fp, err := vol.Open(rel)
		if err != nil {
			return err
		}
		_, cerr := io.Copy(tw, fp)
		_ = fp.Close()
		return cerr
	}

	for _, src := range sources {
		vol, rel, err := resolveVFSPath(ctx, p.Dir, src)
		if err != nil {
			return cleanup(err)
		}
		arcName := src
		if idx := strings.Index(arcName, ":"); idx >= 0 {
			arcName = arcName[idx+1:]
		}
		if err := addPath(vol, rel, arcName); err != nil {
			return cleanup(err)
		}
	}

	if err := tw.Close(); err != nil {
		return cleanup(err)
	}
	if gw != nil {
		if err := gw.Close(); err != nil {
			if closer != nil {
				_ = closer.Close()
			}
			return err
		}
	}
	if closer != nil {
		return closer.Close()
	}
	return nil
}

func openTarReader(ctx context.Context, p *proc.Proc, archivePath string, useGzip bool) (*tar.Reader, func(), error) {
	var r io.Reader = p.Stdin
	var closers []io.Closer
	if archivePath != "" && archivePath != "-" {
		fp, err := openVFSFile(ctx, p.Dir, archivePath)
		if err != nil {
			return nil, nil, err
		}
		r = fp
		closers = append(closers, fp)
	}
	if useGzip {
		gr, err := gzip.NewReader(r)
		if err != nil {
			for _, c := range closers {
				_ = c.Close()
			}
			return nil, nil, err
		}
		r = gr
		closers = append(closers, gr)
	}
	closeAll := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i].Close()
		}
	}
	return tar.NewReader(r), closeAll, nil
}

func tarList(ctx context.Context, p *proc.Proc, archivePath string, useGzip bool) error {
	tr, closeAll, err := openTarReader(ctx, p, archivePath, useGzip)
	if err != nil {
		return err
	}
	defer closeAll()

	w := bufio.NewWriter(p.Stdout)
	for {
		if err := ctx.Err(); err != nil {
			_ = w.Flush()
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = w.Flush()
			return err
		}
		if _, err := fmt.Fprintln(w, hdr.Name); err != nil {
			return err
		}
	}
	return w.Flush()
}

func tarExtract(ctx context.Context, p *proc.Proc, archivePath string, useGzip, verbose bool) error {
	tr, closeAll, err := openTarReader(ctx, p, archivePath, useGzip)
	if err != nil {
		return err
	}
	defer closeAll()

	baseDir := p.Dir
	if baseDir == "" {
		baseDir = "/"
	}
	vol, baseRel, err := resolveVFSPath(ctx, baseDir, baseDir)
	if err != nil {
		return err
	}
	if !vfs.IsWritable(vol) {
		return fmt.Errorf("%s: %w", baseDir, vfs.ErrReadOnly)
	}
	writable := vol.(vfs.Writable)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "/"))
		if clean == "." || clean == "" {
			continue
		}
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("tar: unsafe path %q", hdr.Name)
		}
		targetRel := joinRelPath(baseRel, clean)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := mkdirAllVFS(writable, targetRel); err != nil {
				return err
			}
		case tar.TypeReg, 0:
			parent := path.Dir(targetRel)
			if parent != "." && parent != "" {
				if err := mkdirAllVFS(writable, parent); err != nil {
					return err
				}
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				return err
			}
			if err := writable.WriteFile(targetRel, data); err != nil {
				return err
			}
		}
		if verbose {
			fmt.Fprintln(p.Stdout, hdr.Name)
		}
	}
	return nil
}

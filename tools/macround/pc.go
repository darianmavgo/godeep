//go:build !godeep

package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// export is the clean tree that images are built from, so that nobody's
// unfinished files get into one.
var export = filepath.Join("bin", "clean", "ship10")

func image(short string) string {
	return filepath.Join("bin", "deploy", "godeep-applem1-"+short+".img")
}

func git(ctx context.Context, args ...string) (string, error) { return gitIn(ctx, ".", args...) }

func gitIn(ctx context.Context, dir string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", args...)
	c.Dir = dir
	var wrong bytes.Buffer
	c.Stderr = &wrong
	out, err := c.Output()
	if err != nil {
		err = fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(wrong.Bytes()))
	}
	return strings.TrimSpace(string(out)), err
}

// goIn runs go in the export and returns what it printed.
func goIn(ctx context.Context, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "go", args...)
	c.Dir, c.Env = export, append(os.Environ(), "GOFLAGS=-buildvcs=false -trimpath")
	quietly(c)
	out, err := c.CombinedOutput()
	return string(out), err
}

// check runs tests of the working tree.
func check(ctx context.Context, only string, pkgs []string) error {
	args := []string{"test", "-p", "2", "-count=1", "-timeout", "8m"}
	if only != "" {
		args = append(args, "-run", only)
	}
	c := exec.CommandContext(ctx, "go", append(args, pkgs...)...)
	quietly(c)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}

// goInto is goIn that writes to a file as it goes, so that a test that hangs
// can be seen.
func goInto(ctx context.Context, file string, args ...string) (string, error) {
	f, err := os.Create(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	c := exec.CommandContext(ctx, "go", args...)
	c.Dir, c.Env = export, append(os.Environ(), "GOFLAGS=-buildvcs=false -trimpath")
	c.Stdout, c.Stderr = f, f
	quietly(c)
	err = c.Run()
	out, rerr := os.ReadFile(file)
	return string(out), errors.Join(err, rerr)
}

// exported brings the export to commit and returns the commit's whole name.
func exported(ctx context.Context, commit string) (string, error) {
	if _, err := git(ctx, "fetch", "-q"); err != nil {
		return "", err
	}
	full, err := git(ctx, "rev-parse", "--verify", commit+"^{commit}")
	if err != nil {
		return "", err
	}
	head := filepath.Join(export, ".git", "HEAD") // godev reads the version there
	was, err := os.ReadFile(head)
	if err != nil {
		return "", err
	}
	old := strings.TrimSpace(string(was))
	if old == full {
		return full, nil
	}
	gone, err := git(ctx, "diff", "--no-renames", "--name-only", "--diff-filter=D", old, full)
	if err != nil {
		return "", err
	}
	for _, f := range strings.Fields(gone) {
		if !filepath.IsLocal(f) {
			return "", fmt.Errorf("file %q", f)
		}
		if err := os.Remove(filepath.Join(export, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	c := exec.CommandContext(ctx, "git", "archive", "--format=tar", full)
	pipe, err := c.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	if err := untar(pipe, export); err != nil {
		_ = c.Process.Kill()
		_ = c.Wait()
		return "", err
	}
	if err := c.Wait(); err != nil {
		return "", err
	}
	return full, os.WriteFile(head, []byte(full+"\n"), 0o644)
}

func untar(r io.Reader, dir string) error {
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if err == io.EOF {
			_, err = io.Copy(io.Discard, r)
			return err
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if !filepath.IsLocal(h.Name) {
			return fmt.Errorf("file %q", h.Name)
		}
		p := filepath.Join(dir, h.Name)
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(p, 0o755)
		case tar.TypeReg:
			b, rerr := io.ReadAll(t)
			if rerr != nil {
				return rerr
			}
			if was, rerr := os.ReadFile(p); rerr == nil && bytes.Equal(was, b) {
				continue // its time stays, and go's cache with it
			}
			if err = os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
				err = os.WriteFile(p, b, 0o644)
			}
		case tar.TypeSymlink: // none that a build needs; Windows may refuse them
		}
		if err != nil {
			return err
		}
	}
}

func build(ctx context.Context, commit string, has []string) error {
	full, err := exported(ctx, commit)
	if err != nil {
		return err
	}
	short := full[:8]
	for _, h := range has {
		if _, err := git(ctx, "merge-base", "--is-ancestor", h, full); err != nil {
			return fmt.Errorf("%s isn't in %s", h, short)
		}
		say("has %s", h)
	}
	exe, err := filepath.Abs(filepath.Join("bin", "deploy", "godeep-"+short+".exe"))
	if err != nil {
		return err
	}
	if out, err := goIn(ctx, "build", "-o", exe, "./cmd/godeep"); err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	img := filepath.Join(export, "bin", "godeep-arm64", "godeep-applem1.img")
	if err := os.Remove(img); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The owner hasn't decided whether images carry their web sessions: godev
	// takes them from PRIVATE_DIR, and into this PC's database too.
	private, err := os.MkdirTemp("", "macround-private")
	if err != nil {
		return err
	}
	defer os.Remove(private)
	if out, err := goIn(ctx, "run", "-p", "4", "./cmd/godeep", "godev", "godeep-native", "PRIVATE_DIR="+private); err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	web, err := os.ReadFile(filepath.Join(export, "apps", "sh", "secrets", "web_accounts.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !noSessions(web) {
		return errors.New("the export has a web session in web_accounts.json: no image")
	}
	b, err := os.ReadFile(img)
	if err != nil {
		return err
	}
	if !bytes.Contains(b, []byte(short)) {
		return fmt.Errorf("the image doesn't name %s", short)
	}
	if hasSessions(b) {
		return errors.New("the image has a web session in it: not kept")
	}
	if err := os.WriteFile(image(short), b, 0o644); err != nil {
		return err
	}
	say("built %s, %d MB", image(short), len(b)>>20)
	return nil
}

// noSessions reports whether a web_accounts.json is missing or has no account.
func noSessions(b []byte) bool {
	b = bytes.TrimSpace(b)
	return len(b) == 0 || string(b) == "[]" || string(b) == "null"
}

// hasSessions reports whether an image has such a file with an account in it,
// as godev writes it.
func hasSessions(img []byte) bool {
	return bytes.Contains(img, []byte("[\n  {\n    \"account\": \""))
}

// test runs nofakes, vet and the tests in the export; with only, just the tests
// whose names match.
func test(ctx context.Context, commit, base, only string, pkgs []string) error {
	full, err := exported(ctx, commit)
	if err != nil {
		return err
	}
	if len(pkgs) == 0 {
		names, err := git(ctx, "diff", "--name-only", base, full)
		if err != nil {
			return err
		}
		for _, d := range changed(strings.Split(names, "\n")) {
			if l, _ := filepath.Glob(filepath.Join(export, d, "*.go")); len(l) > 0 {
				pkgs = append(pkgs, "./"+d)
			}
		}
	}
	bad := false
	rounds := [][]string{{"run", "./cmd/godeep", "nofakes"}, {"vet", "./..."}, append([]string{"test", "-p", "2", "-count=1", "-timeout", "25m"}, pkgs...)}
	if only != "" {
		rounds = [][]string{append([]string{"test", "-v", "-run", only, "-p", "2", "-count=1", "-timeout", "20m"}, pkgs...)}
	}
	for _, args := range rounds {
		say("go %s", strings.Join(args, " "))
		file := filepath.Join("bin", "deploy", "test-"+full[:8]+"-"+args[0]+".txt")
		out, err := goInto(ctx, file, args...)
		show := 0
		for _, l := range strings.Split(out, "\n") {
			if t := strings.TrimSpace(l); strings.HasPrefix(t, "--- FAIL") || strings.HasPrefix(t, "FAIL") || strings.HasPrefix(t, "panic") {
				show = 4
			}
			if show > 0 || args[0] != "test" && err != nil {
				fmt.Printf("  %.220s\n", l)
				show--
			}
		}
		if err != nil {
			bad = true
			say("%v; all of it: %s", err, file)
			continue
		}
		say("fine")
	}
	if bad {
		return errors.New("not everything passed")
	}
	return nil
}

// save puts files into a folder of godeep-private and pushes them. Files that
// are there already stay.
func (m *mac) save(ctx context.Context, folder, message string, withShot bool, files []string) error {
	repo := filepath.Join("..", "godeep-private")
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		return err
	}
	folder = clean(folder)
	dir := filepath.Join(repo, "captures", folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	at := time.Now().Format("150405")
	var added []string
	add := func(name string, b []byte) error {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			ext := filepath.Ext(name)
			p = filepath.Join(dir, strings.TrimSuffix(name, ext)+"-"+at+ext)
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if _, err := f.Write(b); err != nil {
			_ = f.Close()
			return err
		}
		rel, _ := filepath.Rel(repo, p)
		added = append(added, filepath.ToSlash(rel))
		say("%s, %d bytes", filepath.ToSlash(rel), len(b))
		return f.Close()
	}
	cmds := map[string]string{"dmesg.txt": "dmesg"}
	ls, err := m.exec(ctx, "ls /ram")
	if err != nil {
		return err
	}
	for _, log := range gomiumLog.FindAllString(string(ls), -1) {
		cmds[log] = "cat /ram/" + log
	}
	for name, cmd := range cmds {
		b, err := m.exec(ctx, cmd)
		if err != nil {
			say("without %s: %v", name, err)
			continue
		}
		if err := add(name, b); err != nil {
			return err
		}
	}
	if withShot {
		p := filepath.Join("bin", "deploy", "look", "save-"+at+".jpg")
		if err := m.shot(ctx, p); err != nil {
			return err
		}
		files = append(files, p)
	}
	for _, f := range files {
		name := filepath.Base(f)
		if ext := filepath.Ext(name); ext == ".db" || strings.Contains(f, "backup-") {
			return fmt.Errorf("%s: database backups stay on this PC", f)
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := add(name, b); err != nil {
			return err
		}
	}
	if len(added) == 0 {
		return errors.New("nothing to save")
	}
	if message == "" {
		message = folder
	}
	if _, err := gitIn(ctx, repo, append([]string{"add", "--"}, added...)...); err != nil {
		return err
	}
	message += "\n\nCo-Authored-By: Claude <noreply@anthropic.com>"
	if _, err := gitIn(ctx, repo, append([]string{"commit", "-q", "-m", message, "--"}, added...)...); err != nil {
		return err
	}
	if _, err := gitIn(ctx, repo, "push", "-q", "origin", "HEAD"); err != nil {
		return err
	}
	head, err := gitIn(ctx, repo, "rev-parse", "--short", "HEAD")
	say("godeep-private %s", head)
	return err
}

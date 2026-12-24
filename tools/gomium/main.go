// Command gomium renames GoFar to Gomium, as Darian asked on 2026-12-24.
//
//	go run ./tools/gomium rename   rename everything in this clone (nothing is committed)
//	go run ./tools/gomium carry    take local commits made before the rename over it
//
// rename is for the newest main with a clean tree; it is one commit, and only
// that commit. It can be run again on a newer main as long as none has it.
//
// carry is for a clone with commits of its own when origin/main has the
// rename: it merges the main from before it, renames the same way, and
// commits the result as a merge with the rename, which leaves no conflicts
// from the names. Whatever came after the rename is merged as always then.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
)

// subject is that of the commit with the rename.
const subject = "Rename GoFar to Gomium"

func main() {
	what := ""
	if len(os.Args) == 2 {
		what = os.Args[1]
	}
	var err error
	switch what {
	case "rename":
		err = rename()
	case "carry":
		err = carry()
	default:
		err = errors.New("usage: go run ./tools/gomium rename|carry")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gomium:", err)
		os.Exit(1)
	}
}

func run(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	var out, bad bytes.Buffer
	c.Stdout, c.Stderr = &out, &bad
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("%s %s: %w\n%s%s", name, strings.Join(args[:min(3, len(args))], " "), err, out.String(), bad.String())
	}
	return strings.TrimSpace(out.String()), nil
}

func clean() error {
	if s, err := run("git", "status", "--porcelain", "--untracked-files=no"); err != nil || s != "" {
		return errors.Join(err, errors.New("commit your changes first:\n"+s))
	}
	return nil
}

// kept is what has the old name in it and keeps it: GoDeep, GoWide and GoFar
// are the README's three measures of the system, not the browser.
var kept = []string{
	"GoDeep, GoWide, GoFar", "godeep-gowide-gofar", "- **GoFar:** how many secure protocols", "### GoFar: secure protocols",
	"rename GoFar to",
}

var names = strings.NewReplacer(
	"gofar=G OW1 F AA1 R", "gomium=G OW1 M IY AX M", // how the voice says it
	"GoFar", "Gomium", "gofargio", "gomiumgio", "gofar", "gomium", "GOFAR", "GOMIUM", "Gofar", "Gomium",
)

func renamed(s string) string {
	for i, k := range kept {
		s = strings.ReplaceAll(s, k, fmt.Sprintf("\x00%d\x00", i))
	}
	s = names.Replace(s)
	for i, k := range kept {
		s = strings.ReplaceAll(s, fmt.Sprintf("\x00%d\x00", i), k)
	}
	return s
}

// skipped are files that are not about the browser, or are history.
func skipped(f string) bool {
	return strings.HasPrefix(f, "goos-godeep-goarch-arm64/") || strings.HasPrefix(f, "docs/TargetMyMacProgress") ||
		strings.HasPrefix(f, "tools/gomium/") || strings.HasSuffix(f, ".sqlite") || f == "docs/progress.db" ||
		f == "docs/capability3d/godeep_capability_3d.html" // made from the .sqlite
}

func rename() error {
	if err := clean(); err != nil {
		return err
	}
	top, err := run("git", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if err := os.Chdir(top); err != nil {
		return err
	}
	if _, err := os.Stat("apps/gofar"); err != nil {
		return errors.New("this tree has no apps/gofar: it is renamed already")
	}
	list, err := run("git", "ls-files", "-z")
	if err != nil {
		return err
	}
	var format []string
	files, moved := 0, 0
	for _, f := range strings.Split(strings.Trim(list, "\x00"), "\x00") {
		if skipped(f) {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		to := renamed(f)
		if to != f {
			if _, err := os.Stat(to); err == nil {
				return fmt.Errorf("%s is there already", to)
			}
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}
			if err := os.Rename(f, to); err != nil {
				return err
			}
			moved++
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			continue
		}
		s := renamed(string(b))
		if s == string(b) {
			continue
		}
		st, err := os.Stat(to)
		if err != nil {
			return err
		}
		if err := os.WriteFile(to, []byte(s), st.Mode()); err != nil {
			return err
		}
		files++
		if strings.HasSuffix(to, ".go") {
			format = append(format, to)
		}
	}
	for _, e := range edits {
		b, err := os.ReadFile(e.file)
		if err != nil {
			return err
		}
		if n := strings.Count(string(b), e.old); n != 1 {
			return fmt.Errorf("%s has %q %d times, not once: main has changed there, look at edits in tools/gomium", e.file, e.old, n)
		}
		if err := os.WriteFile(e.file, []byte(strings.Replace(string(b), e.old, e.new, 1)), 0o644); err != nil {
			return err
		}
	}
	for name, text := range added {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			return err
		}
		format = append(format, name)
	}
	for len(format) > 0 {
		n := min(100, len(format))
		if _, err := run("gofmt", append([]string{"-w"}, format[:n]...)...); err != nil {
			return err
		}
		format = format[n:]
	}
	if err := progress("docs/progress.db"); err != nil {
		return err
	}
	if _, err := run("go", "run", "./cmd/godeep", "godev", "progress", "md"); err != nil {
		return err
	}
	if _, err := run("git", "add", "-A", "--", "."); err != nil {
		return err
	}
	fmt.Printf("%d files moved, %d changed, all staged\n", moved, files)
	return nil
}

// progress gives the rows of the progress table the new name.
func progress(file string) error {
	db, err := sqlite3.Open(file)
	if err != nil {
		return err
	}
	defer db.Close()
	var sql strings.Builder
	sql.WriteString("BEGIN IMMEDIATE;")
	for _, t := range []struct{ table, columns string }{
		{"capabilities", "driver capability notes"}, {"events", "driver capability value"}, {"platform_caps", "notes"},
	} {
		for _, c := range strings.Fields(t.columns) {
			for _, n := range [][2]string{{"GoFar", "Gomium"}, {"gofar", "gomium"}, {"GOFAR", "GOMIUM"}} {
				fmt.Fprintf(&sql, "UPDATE %s SET %s = replace(%[2]s, '%[3]s', '%s') WHERE instr(%[2]s, '%[3]s');", t.table, c, n[0], n[1])
			}
		}
	}
	sql.WriteString("COMMIT;")
	return db.Exec(sql.String())
}

func carry() error {
	if err := clean(); err != nil {
		return err
	}
	if _, err := run("git", "fetch", "origin", "main"); err != nil {
		return err
	}
	at, err := run("git", "log", "--format=%H", "--fixed-strings", "--grep="+subject, "-1", "FETCH_HEAD")
	if err != nil || at == "" {
		return errors.Join(err, errors.New("origin/main has no rename yet"))
	}
	if _, err := run("git", "merge-base", "--is-ancestor", at, "HEAD"); err == nil {
		return errors.New("this clone has the rename already")
	}
	if _, err := run("git", "merge", "--no-edit", at+"^"); err != nil {
		return fmt.Errorf("merging the main from before the rename: resolve this, commit, and run carry again\n%w", err)
	}
	if err := rename(); err != nil {
		return err
	}
	tree, err := run("git", "write-tree")
	if err != nil {
		return err
	}
	head, err := run("git", "commit-tree", tree, "-p", "HEAD", "-p", at, "-m", "Merge the rename of GoFar to Gomium")
	if err != nil {
		return err
	}
	if _, err := run("git", "reset", "--soft", head); err != nil {
		return err
	}
	fmt.Println("the rename is under your commits now; merge origin/main for what came after it")
	return nil
}

// Command mainguard tests what a push changed, and says which tests the push
// broke. GitHub runs it for each push to main (.github/workflows/main-guard.yml).
//
//	go run ./tools/mainguard -before COMMIT [-part 1/3]
//
// It runs the tests of the packages with changed files and of those that
// import them. What fails is run again, for some tests depend on the clock. If
// it fails again, the same tests run on the commit before the push: those that
// pass there are the push's, and the others were broken before.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type pkg struct {
	ImportPath, Dir                 string
	Deps, TestImports, XTestImports []string
	TestGoFiles, XTestGoFiles       []string
}

func main() {
	before := flag.String("before", "HEAD^", "the commit before the push")
	part := flag.String("part", "1/1", "which part of the packages, of how many")
	list := flag.Bool("list", false, "only list the packages")
	flag.Parse()
	var n, of int
	if _, err := fmt.Sscanf(*part, "%d/%d", &n, &of); err != nil || n < 1 || n > of {
		check(fmt.Errorf("-part %s: want 1/3", *part))
	}
	out, err := output(".", "git", "diff", "--name-only", *before, "HEAD")
	check(err)
	all, err := packages()
	check(err)
	root, err := os.Getwd()
	check(err)
	test := touched(all, root, strings.Fields(out))
	var mine []string
	for i, p := range test {
		if i%of == n-1 {
			mine = append(mine, p)
		}
	}
	fmt.Printf("%d packages to test, %d in this part\n", len(test), len(mine))
	if *list || len(mine) == 0 {
		fmt.Println(strings.Join(mine, "\n"))
		return
	}
	failed := run(".", mine, "")
	if len(failed) > 0 {
		fmt.Println("== once more:", failed)
		failed = again(".", failed)
	}
	if len(failed) == 0 {
		fmt.Println("all pass")
		return
	}
	old := filepath.Join(os.TempDir(), "mainguard-before")
	_, err = output(".", "git", "worktree", "add", "--detach", old, *before)
	check(err)
	defer func() { _, _ = output(".", "git", "worktree", "remove", "--force", old) }()
	was := again(old, failed)
	var broke, had []string
	for _, f := range slices.Sorted(maps.Keys(failed)) {
		if was[f] {
			had = append(had, f)
		} else {
			broke = append(broke, f)
		}
	}
	log, _ := output(".", "git", "log", "--no-merges", "--format=%h %s", *before+"..HEAD")
	var b strings.Builder
	if len(had) > 0 {
		fmt.Fprintf(&b, "Broken before this push already:\n\n- %s\n\n", strings.Join(had, "\n- "))
	}
	if len(broke) > 0 {
		fmt.Fprintf(&b, "**Broken by this push:**\n\n- %s\n\nIts commits:\n\n```\n%s```\n", strings.Join(broke, "\n- "), log)
	}
	fmt.Print(b.String())
	if name := os.Getenv("GITHUB_STEP_SUMMARY"); name != "" {
		_ = os.WriteFile(name, []byte(b.String()), 0o644)
	}
	if len(broke) > 0 {
		_, _ = output(".", "git", "worktree", "remove", "--force", old)
		os.Exit(1)
	}
}

func packages() ([]pkg, error) {
	out, err := output(".", "go", "list", "-e", "-json=ImportPath,Dir,Deps,TestImports,XTestImports,TestGoFiles,XTestGoFiles", "./...")
	if err != nil {
		return nil, err
	}
	var all []pkg
	for d := json.NewDecoder(strings.NewReader(out)); ; {
		var p pkg
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			return all, nil
		} else if err != nil {
			return nil, err
		}
		all = append(all, p)
	}
}

// touched are the packages with tests that files, relative to root, can break:
// those they lie in (or below, for testdata and embedded files), and those that
// import these.
func touched(all []pkg, root string, files []string) (out []string) {
	at := map[string]string{} // folder: package
	deps := map[string][]string{}
	for _, p := range all {
		rel, err := filepath.Rel(root, p.Dir)
		if err == nil {
			at[filepath.ToSlash(rel)] = p.ImportPath
		}
		deps[p.ImportPath] = p.Deps
	}
	hit, everything := map[string]bool{}, false
	for _, f := range files {
		if f == "go.mod" || f == "go.sum" {
			everything = true
		}
		if strings.HasSuffix(f, ".md") || strings.HasPrefix(f, "docs/") {
			continue
		}
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			if p, ok := at[d]; ok {
				hit[p] = true
				break
			}
		}
	}
	for _, p := range all {
		if len(p.TestGoFiles)+len(p.XTestGoFiles) == 0 {
			continue
		}
		uses := everything || hit[p.ImportPath]
		for _, d := range p.Deps {
			uses = uses || hit[d]
		}
		for _, d := range slices.Concat(p.TestImports, p.XTestImports) {
			uses = uses || hit[d] || slices.ContainsFunc(deps[d], func(d string) bool { return hit[d] })
		}
		if uses {
			out = append(out, p.ImportPath)
		}
	}
	slices.Sort(out)
	return out
}

// run tests packages in dir and returns what fails, as "package Test", or
// "package (build)".
func run(dir string, pkgs []string, only string) map[string]bool {
	args := []string{"test", "-json", "-timeout", "15m"}
	if only != "" {
		args = append(args, "-count=1", "-run", only)
	}
	cmd := exec.Command("go", append(args, pkgs...)...)
	cmd.Dir = dir
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.StdoutPipe()
	check(err)
	check(cmd.Start())
	failed, whole := map[string]bool{}, map[string]bool{}
	said := map[string][]string{}
	in := bufio.NewScanner(out)
	in.Buffer(nil, 64<<20)
	for in.Scan() {
		var e struct{ Action, Package, Test, Output string }
		if json.Unmarshal(in.Bytes(), &e) != nil {
			continue
		}
		test, _, _ := strings.Cut(e.Test, "/")
		id := e.Package + " " + test
		switch {
		case e.Action == "output":
			said[id] = append(said[id], e.Output)
		case e.Action == "fail" && test != "":
			failed[id] = true
		case e.Action == "fail":
			whole[e.Package] = true
			fmt.Println("FAIL", e.Package)
		case e.Action == "pass" && test == "":
			fmt.Println("ok  ", e.Package)
		}
	}
	_ = cmd.Wait()
	for p := range whole {
		some := false
		for f := range failed {
			some = some || strings.HasPrefix(f, p+" ")
		}
		if !some { // it doesn't build, or ended before its tests did
			failed[p+" (build)"] = true
			said[p+" (build)"] = said[p+" "]
		}
	}
	for f := range failed {
		l := said[f]
		fmt.Printf("--- %s\n%s\n", f, strings.Join(l[max(0, len(l)-60):], ""))
	}
	if errs.Len() > 0 {
		fmt.Println(errs.String())
	}
	return failed
}

// again runs only those tests that failed, and returns which fail still.
func again(dir string, failed map[string]bool) map[string]bool {
	tests := map[string][]string{}
	for f := range failed {
		p, t, _ := strings.Cut(f, " ")
		tests[p] = append(tests[p], t)
	}
	out := map[string]bool{}
	for _, p := range slices.Sorted(maps.Keys(tests)) {
		only := "^(" + strings.Join(tests[p], "|") + ")$"
		if slices.Contains(tests[p], "(build)") {
			only = ""
		}
		maps.Copy(out, run(dir, []string{p}, only))
	}
	return out
}

func output(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var errs bytes.Buffer
	cmd.Stderr = &errs
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, errs.String())
	}
	return string(b), nil
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "mainguard:", err)
		os.Exit(2)
	}
}

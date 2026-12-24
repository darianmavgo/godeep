package nofakes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogged(t *testing.T) {
	paths := loggedPaths("`not/a/row.go`\n| Date | Where | Commit |\n|---|---|---|\n| 2026-12-24 | `a/x.go`, `b/` and `c/...` (`Fn`) | `d/y.go` |\n")
	for p, want := range map[string]bool{
		"a/x.go": true, "a/y.go": false, "b/z.go": true, "b/in/z.go": false, "c/in/z.go": true, "c/z.go": true,
		"cc/z.go": false, "d/y.go": false, "not/a/row.go": false,
	} {
		if got := logged(filepath.FromSlash(p), paths); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestImportsUnsafe(t *testing.T) {
	for src, want := range map[string]bool{
		"package x\nimport \"unsafe\"\n":                          true,
		"package x\nimport (\n\t_ \"unsafe\"\n)\n":                true,
		"package x\n// import \"unsafe\"\nvar s = `\"unsafe\"`\n": false,
	} {
		p := filepath.Join(t.TempDir(), "x.go")
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := importsUnsafe(p); got != want {
			t.Errorf("%q: %v", src, got)
		}
	}
}

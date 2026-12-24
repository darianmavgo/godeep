package main

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestTouched(t *testing.T) {
	root := t.TempDir()
	p := func(name string, deps, testImports []string, tests bool) pkg {
		out := pkg{ImportPath: "m/" + name, Dir: filepath.Join(root, filepath.FromSlash(name)), Deps: deps, TestImports: testImports}
		if tests {
			out.TestGoFiles = []string{"x_test.go"}
		}
		return out
	}
	all := []pkg{
		p("a", nil, nil, true),
		p("b", []string{"m/a"}, nil, true),
		p("c", nil, []string{"m/b"}, true),
		p("d", nil, nil, true),
		p("e", []string{"m/a"}, nil, false),
	}
	for _, c := range []struct {
		files, want []string
	}{
		{[]string{"a/x.go"}, []string{"m/a", "m/b", "m/c"}},
		{[]string{"b/testdata/deep/x.html"}, []string{"m/b", "m/c"}},
		{[]string{"d/x.go"}, []string{"m/d"}},
		{[]string{"docs/x.html", "a/README.md", "Makefile"}, nil},
		{[]string{"go.mod"}, []string{"m/a", "m/b", "m/c", "m/d"}},
	} {
		if got := touched(all, root, c.files); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.files, got, c.want)
		}
	}
}

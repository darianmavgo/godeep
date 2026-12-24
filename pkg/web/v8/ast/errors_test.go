package ast_test

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"testing"

	_ "godeep/pkg/web/v8" // checks regular expressions
	"godeep/pkg/web/v8/ast"
)

//go:embed testdata/errors.txt
var chromiumErrors string

// TestErrorsAsChromium checks the text and the place of syntax errors.
func TestErrorsAsChromium(t *testing.T) {
	// Not parsed yet as in Chromium: it has no accessor fields.
	differ := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(chromiumErrors), "\n")[1:] {
		f := strings.SplitN(l, "\t", 3)
		src, err := strconv.Unquote(f[2])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(src, "accessor") {
			differ[src] = true
			continue
		}
		got := "no error"
		if _, err := ast.Parse(src); err != nil {
			se := err.(*ast.SyntaxError)
			got = fmt.Sprintf("%d:%d\t%s", se.Line, se.Col, se.Msg)
		}
		if want := f[0] + "\t" + f[1]; got != want {
			t.Errorf("%q\n got %s\nwant %s", src, got, want)
		}
	}
	if len(differ) > 4 {
		t.Errorf("%d scripts are left out", len(differ))
	}
}

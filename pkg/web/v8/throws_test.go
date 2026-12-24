package v8_test

import (
	"context"
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"godeep/pkg/web/v8"
)

//go:embed testdata/throws.txt
var chromiumThrows string

// TestThrowsAsChromium checks the text and the place of errors that scripts
// don't catch.
func TestThrowsAsChromium(t *testing.T) {
	for _, l := range strings.Split(strings.TrimSpace(chromiumThrows), "\n")[1:] {
		l, known := strings.CutPrefix(l, "!")
		f := strings.SplitN(l, "\t", 3)
		src, err := strconv.Unquote(f[2])
		if err != nil {
			t.Fatal(err)
		}
		iso := v8.NewIsolate(v8.DefaultTierConfig())
		got := "no error"
		if _, err := iso.EvalNamed(context.Background(), src, "a.js"); err != nil {
			_, line, col := iso.Where(err)
			got = fmt.Sprintf("%d:%d\t%s", line, col, strings.TrimPrefix(err.Error(), "Uncaught "))
		}
		switch want := f[0] + "\t" + f[1]; {
		case got != want && !known:
			t.Errorf("%q\n got %s\nwant %s", src, got, want)
		case got == want && known:
			t.Errorf("%q is as in Chromium now: take its ! away", src)
		}
	}
}

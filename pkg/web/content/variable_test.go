package content

import (
	"encoding/base64"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// near is whether two lines are the same but for widths that differ by a tenth,
// which is the rounding of letters' widths.
func near(a, b string) bool {
	x, y := strings.Fields(a), strings.Fields(b)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] == y[i] {
			continue
		}
		v, err := strconv.ParseFloat(x[i], 64)
		w, err2 := strconv.ParseFloat(y[i], 64)
		if err != nil || err2 != nil || math.Abs(v-w) > 0.11 {
			return false
		}
	}
	return true
}

// A variable font as Chromium 162 has it: testdata/variable.txt is what the page
// says there, line by line. The font is RobotoExtremo-VF.subset.ttf of the web
// platform tests, with the axes wght, wdth and opsz.
func TestVariableFonts(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("testdata/variable." + name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r", "")
	}
	font := base64.StdEncoding.EncodeToString([]byte(func() string { b, _ := os.ReadFile("testdata/variable.ttf"); return string(b) }()))
	p := framed(t, map[string]string{"/": strings.ReplaceAll(read("html"), "FONT", font)}, nil)
	until(t, p, "the page", func() bool { return eval(t, p, `done`) != "" })
	got, want := strings.Split(eval(t, p, `done`), "\n"), strings.Split(strings.TrimSpace(read("txt")), "\n")
	for i := range max(len(got), len(want)) {
		if i >= len(got) || i >= len(want) || !near(got[i], want[i]) {
			t.Errorf("line %d:\n got %s\nwant %s", i+1, strings.Join(got[min(i, len(got)):min(i+1, len(got))], ""), strings.Join(want[min(i, len(want)):min(i+1, len(want))], ""))
		}
	}
}

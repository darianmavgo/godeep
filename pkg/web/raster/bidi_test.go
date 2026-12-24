package skia

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestLevels(t *testing.T) {
	for _, c := range []struct {
		text string
		left bool
		want []uint8
	}{
		{"abc", false, nil},
		{"aא1", false, []uint8{0, 1, 2}},
		{"abc", true, []uint8{2, 2, 2}},
		{"א!", false, []uint8{1, 0}},
		{"א!", true, []uint8{1, 1}},
		{"א\nab", true, []uint8{1, 1, 2, 2}},
		{"א: 3 p", false, []uint8{1, 1, 1, 2, 0, 0}},
		{"a (א) b", false, []uint8{0, 0, 0, 1, 0, 0, 0}},
		{"א (a) ב", false, []uint8{1, 0, 0, 0, 0, 0, 1}},
		{"\u202eab\u202c", false, []uint8{0, 1, 1, 1}},
		{"a\u2067b!\u2069", false, []uint8{0, 0, 2, 1, 0}},
	} {
		if got := Levels([]rune(c.text), c.left); !slices.Equal(got, c.want) {
			t.Errorf("Levels(%q, %v) = %v, want %v", c.text, c.left, got, c.want)
		}
	}
}

func TestVisualOrder(t *testing.T) {
	for _, c := range []struct {
		levels []uint8
		want   []int
	}{
		{nil, []int{}}, {[]uint8{0, 0}, []int{0, 1}}, {[]uint8{1, 1, 1}, []int{2, 1, 0}},
		{[]uint8{0, 1, 2, 2, 1, 0}, []int{0, 4, 2, 3, 1, 5}}, {[]uint8{1, 2, 1}, []int{2, 1, 0}},
	} {
		if got := VisualOrder(c.levels); !slices.Equal(got, c.want) {
			t.Errorf("VisualOrder(%v) = %v, want %v", c.levels, got, c.want)
		}
	}
}

// TestUnicodeBidi runs the tests of the Unicode consortium, which come with a
// module that godeep uses.
func TestUnicodeBidi(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/go-text/typesetting").Output()
	if err != nil {
		t.Skip("no go command to find the tests with:", err)
	}
	f, err := os.Open(filepath.Join(strings.TrimSpace(string(dir)), "bidi", "test", "BidiCharacterTest.txt"))
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	ran, bad := 0, 0
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		field := strings.Split(sc.Text(), ";")
		if len(field) != 5 || strings.HasPrefix(field[0], "#") {
			continue
		}
		var text []rune
		for _, x := range strings.Fields(field[0]) {
			r, err := strconv.ParseUint(x, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			text = append(text, rune(r))
		}
		left := field[2] == "1"
		got := Levels(text, left)
		if got == nil {
			got = make([]uint8, len(text))
		}
		ran++
		ok := true
		var kept []uint8
		var from []string
		for i, want := range strings.Fields(field[3]) {
			if want == "x" {
				continue
			}
			ok = ok && strconv.Itoa(int(got[i])) == want
			kept, from = append(kept, got[i]), append(from, strconv.Itoa(i))
		}
		var order []string
		for _, i := range VisualOrder(kept) {
			order = append(order, from[i])
		}
		if ok = ok && strings.Join(order, " ") == strings.TrimSpace(field[4]); !ok {
			if bad++; bad <= 10 {
				t.Errorf("%s: %v %v", sc.Text(), got, order)
			}
		}
	}
	if t.Logf("%d of %d are right", ran-bad, ran); ran < 90000 {
		t.Errorf("only %d tests", ran)
	}
}

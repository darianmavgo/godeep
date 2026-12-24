package pic

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Each line of chromium162.txt is what the ImageDecoder of Chromium 162 says of
// a file of its web tests: the name, how many pictures there are, whether they
// move, how often they repeat and their size, then for each picture its format,
// how long it is shown, when, the mean of red, green and blue times alpha and
// of alpha, and a number made from where the pixels are that aren't clear.
func TestMovingAsChromium(t *testing.T) {
	list, err := os.ReadFile("testdata/moving/chromium162.txt")
	if err != nil {
		t.Fatal(err)
	}
	for l := range strings.Lines(string(list)) {
		w := strings.Fields(l)
		b, err := os.ReadFile(filepath.Join("testdata/moving", w[0]))
		if err != nil {
			t.Fatal(err)
		}
		m := DecodeMoving(b)
		if m == nil {
			t.Errorf("%s doesn't move", w[0])
			continue
		}
		repeat := strconv.Itoa(m.Repeat)
		if m.Repeat == Forever {
			repeat = "Infinity"
		}
		if got := fmt.Sprintf("%d %s %dx%d", len(m.Delays), repeat, m.Size.X, m.Size.Y); got != w[1]+" "+w[3]+" "+w[4] {
			t.Errorf("%s: %s, in Chromium %s", w[0], got, w[1:5])
			continue
		}
		p := m.Player()
		check := func(i int) {
			want := strings.Split(w[5+i], ",")
			img := p.Show(i)
			var sum [4]float64
			where := int32(0)
			for k := 0; k < len(img.Pix); k += 4 {
				a := float64(img.Pix[k+3])
				for c := range 3 {
					sum[c] += float64(img.Pix[k+c]) * a / 255
				}
				if sum[3] += a; a > 0 {
					where = where*31 + int32(k)
				}
			}
			off := 0.0
			for c := range sum {
				v, _ := strconv.ParseFloat(want[3+c], 64)
				if c < 3 {
					v /= 255
				}
				off = max(off, math.Abs(sum[c]/float64(m.Size.X*m.Size.Y)-v))
			}
			if off > 1 || strconv.Itoa(int(where)) != want[7] || strconv.FormatInt(m.Delays[i].Microseconds(), 10) != want[1] {
				t.Errorf("%s, picture %d: off by %.2f, shown for %v, in Chromium %s", w[0], i, off, m.Delays[i], want)
			}
		}
		for i := range m.Delays {
			check(i)
		}
		for i := len(m.Delays) - 1; i >= 0; i-- { // backwards, each must be made anew
			check(i)
		}
	}
}

// A damaged file gives no pictures or damaged ones, and never a panic.
func FuzzMoving(f *testing.F) {
	files, _ := filepath.Glob("testdata/moving/*.*")
	for _, name := range files {
		if b, err := os.ReadFile(name); err == nil && len(b) < 5000 && !strings.HasSuffix(name, ".txt") {
			f.Add(b)
			f.Add(b[:len(b)*2/3])
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m := DecodeMoving(b)
		if m == nil || m.Size.X*m.Size.Y > 1<<20 {
			return
		}
		p := m.Player()
		for i := range min(len(m.Delays), 8) {
			if img := p.Show(i); img.Bounds().Size() != m.Size {
				t.Fatalf("picture %d of %v is %v", i, m.Size, img.Bounds())
			}
		}
		p.Show(0)
	})
}

package main

import (
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// judge compares the pictures of a reftest and its reference, which may differ
// as much as the test itself allows.
func (t test) judge(r result, got, want *image.NRGBA) result {
	most, pixels := 0, 0
	for i := 0; i < len(got.Pix); i += 4 {
		d := 0
		for j := range 3 {
			d = max(d, int(got.Pix[i+j])-int(want.Pix[i+j]), int(want.Pix[i+j])-int(got.Pix[i+j]))
		}
		if d > 0 {
			pixels++
			most = max(most, d)
		}
	}
	same := pixels == 0
	if diff, area, ok := t.allowed(); ok && t.Same && !same {
		same = most <= diff && pixels <= area
	}
	if dir := os.Getenv("WPTRUN_PICTURES"); dir != "" && same != t.Same {
		name := filepath.Join(dir, strings.Trim(regexp.MustCompile(`[^\w.-]+`).ReplaceAllString(t.URL, "_"), "_"))
		both := image.NewNRGBA(image.Rect(0, 0, 2*viewW+4, viewH))
		draw.Draw(both, image.Rect(0, 0, viewW, viewH), got, image.Point{}, draw.Src)
		draw.Draw(both, image.Rect(viewW+4, 0, 2*viewW+4, viewH), want, image.Point{}, draw.Src)
		if f, err := os.Create(name + ".png"); err == nil {
			_ = png.Encode(f, both)
			_ = f.Close()
		}
	}
	r.Status = 0
	s := subtest{Name: "picture"}
	if same != t.Same {
		s.Status, s.Message = 1, fmt.Sprintf("%d pixels differ, by up to %d", pixels, most)
	}
	if blank(got) {
		s.Message += " (one color)"
	}
	r.Tests = []subtest{s}
	return r
}

// allowed is the largest difference of a color, and how many pixels may have
// one, that the manifest gives: [[url or null, [[from, to], [from, to]]]].
func (t test) allowed() (diff, area int, ok bool) {
	for _, f := range t.Fuzzy {
		pair, _ := f.([]any)
		if len(pair) != 2 {
			continue
		}
		of, _ := pair[1].([]any)
		if len(of) != 2 {
			continue
		}
		top := func(v any) int {
			r, _ := v.([]any)
			if len(r) != 2 {
				return 0
			}
			n, _ := r[1].(float64)
			return int(n)
		}
		diff, area, ok = max(diff, top(of[0])), max(area, top(of[1])), true
	}
	return diff, area, ok
}

func blank(img *image.NRGBA) bool {
	for i := 4; i < len(img.Pix); i += 4 {
		if !slices.Equal(img.Pix[i:i+3], img.Pix[:3]) {
			return false
		}
	}
	return true
}

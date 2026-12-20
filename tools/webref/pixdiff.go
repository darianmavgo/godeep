package webref

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
)

// BoxMismatch attributes pixel differences to a specific DOM box rectangle.
type BoxMismatch struct {
	Path          string  `json:"path"`
	Rect          Rect    `json:"rect"`
	ChangedPixels int     `json:"changed_pixels"`
	TotalPixels   int     `json:"total_pixels"`
	MismatchPct   float64 `json:"mismatch_pct"`
}

// PixDiffReport summarizes full-frame and per-box pixel mismatches.
type PixDiffReport struct {
	Width         int           `json:"width"`
	Height        int           `json:"height"`
	ChangedPixels int           `json:"changed_pixels"`
	TotalPixels   int           `json:"total_pixels"`
	MismatchPct   float64       `json:"mismatch_pct"`
	BoxMismatches []BoxMismatch `json:"box_mismatches,omitempty"`
}

// DiffImages compares ref and got pixel-by-pixel across RGBA channels, builds a
// heatmap highlighting changed pixels, and computes per-box mismatch
// percentages for every box in boxes that has changed pixels.
func DiffImages(ref, got image.Image, boxes []DOMBox) (*PixDiffReport, *image.RGBA, error) {
	if ref == nil || got == nil {
		return nil, nil, errors.New("webref: ref and got images must be non-nil")
	}
	rb := ref.Bounds()
	gb := got.Bounds()
	w, h := rb.Dx(), rb.Dy()
	if w != gb.Dx() || h != gb.Dy() {
		return nil, nil, fmt.Errorf("webref: image size mismatch: ref=%dx%d got=%dx%d", w, h, gb.Dx(), gb.Dy())
	}

	heatmap := image.NewRGBA(image.Rect(0, 0, w, h))
	report := &PixDiffReport{
		Width:       w,
		Height:      h,
		TotalPixels: w * h,
	}
	if w == 0 || h == 0 {
		return report, heatmap, nil
	}

	// Build a 2D prefix sum of changed pixels for exact O(1) per-box queries.
	stride := w + 1
	prefix := make([]int, stride*(h+1))
	changedTotal := 0

	for y := range h {
		rowSum := 0
		base := (y + 1) * stride
		prevBase := y * stride
		for x := range w {
			rr16, rg16, rb16, ra16 := ref.At(rb.Min.X+x, rb.Min.Y+y).RGBA()
			gr16, gg16, gb16, ga16 := got.At(gb.Min.X+x, gb.Min.Y+y).RGBA()

			rr, rg, rbl, ra := int(rr16>>8), int(rg16>>8), int(rb16>>8), int(ra16>>8)
			gr, gg, gbl, ga := int(gr16>>8), int(gg16>>8), int(gb16>>8), int(ga16>>8)

			maxDelta := max(absInt(rr-gr), absInt(rg-gg), absInt(rbl-gbl), absInt(ra-ga))
			if maxDelta > 0 {
				rowSum++
				changedTotal++
				// Magenta for small deltas shifting toward pure red for large deltas.
				heatmap.SetRGBA(x, y, color.RGBA{
					R: 255,
					G: 0,
					B: uint8(255 - maxDelta),
					A: 255,
				})
			} else {
				luma := (299*rr + 587*rg + 114*rbl) / 1000
				dim := uint8(luma / 3)
				heatmap.SetRGBA(x, y, color.RGBA{
					R: dim,
					G: dim,
					B: dim,
					A: 255,
				})
			}
			prefix[base+x+1] = prefix[prevBase+x+1] + rowSum
		}
	}

	report.ChangedPixels = changedTotal
	report.MismatchPct = pct(changedTotal, report.TotalPixels)

	for _, box := range boxes {
		x0 := clampInt(int(math.Floor(box.Rect.X)), 0, w)
		y0 := clampInt(int(math.Floor(box.Rect.Y)), 0, h)
		x1 := clampInt(int(math.Ceil(box.Rect.X+box.Rect.W)), 0, w)
		y1 := clampInt(int(math.Ceil(box.Rect.Y+box.Rect.H)), 0, h)
		if x1 <= x0 || y1 <= y0 {
			continue
		}
		boxTotal := (x1 - x0) * (y1 - y0)
		boxChanged := prefix[y1*stride+x1] - prefix[y0*stride+x1] - prefix[y1*stride+x0] + prefix[y0*stride+x0]
		if boxChanged == 0 {
			continue
		}
		report.BoxMismatches = append(report.BoxMismatches, BoxMismatch{
			Path:          box.Path,
			Rect:          box.Rect,
			ChangedPixels: boxChanged,
			TotalPixels:   boxTotal,
			MismatchPct:   pct(boxChanged, boxTotal),
		})
	}

	sort.Slice(report.BoxMismatches, func(i, j int) bool {
		a, b := report.BoxMismatches[i], report.BoxMismatches[j]
		if a.MismatchPct != b.MismatchPct {
			return a.MismatchPct > b.MismatchPct
		}
		if a.ChangedPixels != b.ChangedPixels {
			return a.ChangedPixels > b.ChangedPixels
		}
		return a.Path < b.Path
	})

	return report, heatmap, nil
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func pct(part, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(part) * 100.0 / float64(total)
}

package dcp

import (
	"image"
	"testing"
)

func TestCanHWScale(t *testing.T) {
	s := &screen{size: image.Pt(3456, 2234)}
	if !s.canHWScale(1728, 1117, 1728*4) {
		t.Fatal("expected M1 Pro 2x Retina 1728x1117 (6912B stride) to be HW-scalable")
	}
	if s.canHWScale(1728, 1117, 1728*4+4) {
		t.Fatal("expected unaligned stride to be rejected by HW scaler")
	}
	if s.canHWScale(640, 480, 640*4) {
		t.Fatal("expected >4x upscale to be rejected by HW scaler")
	}
	if s.canHWScale(16, 16, 64) {
		t.Fatal("expected <32x32 surface to be rejected by HW scaler")
	}
	s.noHWScale = true
	if s.canHWScale(1728, 1117, 1728*4) {
		t.Fatal("expected noHWScale fallback flag to disable HW scaling")
	}
}

package sh

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestParseDemoArgs(t *testing.T) {
	cases := []struct {
		args    []string
		want    demoOpts
		wantErr bool
	}{
		{nil, demoOpts{mode: "selftest"}, false},
		{[]string{"hw"}, demoOpts{mode: "hw"}, false},
		{[]string{"all"}, demoOpts{mode: "all"}, false},
		{[]string{"record"}, demoOpts{mode: "selftest", record: true}, false},
		{[]string{"record", "hw"}, demoOpts{mode: "hw", record: true}, false},
		{[]string{"record", "all", "/Volumes/GODEEPDATA/Movies/test.mp4"}, demoOpts{mode: "all", record: true, file: "/Volumes/GODEEPDATA/Movies/test.mp4"}, false},
		{[]string{"--record", "selftest"}, demoOpts{mode: "selftest", record: true}, false},
		{[]string{"bogus"}, demoOpts{}, true},
	}
	for _, tc := range cases {
		got, err := parseDemoArgs(tc.args)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseDemoArgs(%v): expected error, got %+v", tc.args, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseDemoArgs(%v): unexpected error: %v", tc.args, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseDemoArgs(%v) = %+v, want %+v", tc.args, got, tc.want)
		}
	}
}

func TestScreenRecordSize(t *testing.T) {
	w, h := screenRecordSize(3456, 2160)
	if w != 1728 || h != 1080 {
		t.Fatalf("3456x2160 -> %dx%d, want 1728x1080", w, h)
	}
	if w%64 != 0 || h%2 != 0 {
		t.Fatalf("alignment broken: %dx%d", w, h)
	}
	w2, h2 := screenRecordSize(1920, 1080)
	if w2 != 1920 || h2 != 1080 {
		t.Fatalf("1920x1080 -> %dx%d, want 1920x1080", w2, h2)
	}
}

func TestEncodeNV12Frame(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 128, 64))
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	for y := 0; y < 64; y++ {
		for x := 0; x < 128; x++ {
			img.SetRGBA(x, y, white)
		}
	}
	raw := encodeNV12Frame(img)
	w := int(binary.LittleEndian.Uint32(raw[0:4]))
	h := int(binary.LittleEndian.Uint32(raw[4:8]))
	if w != 128 || h != 64 {
		t.Fatalf("header = %dx%d, want 128x64", w, h)
	}
	wantLen := 8 + w*h + w*(h/2)
	if len(raw) != wantLen {
		t.Fatalf("len = %d, want %d", len(raw), wantLen)
	}
	// White in BT.709 limited range: Y ~ 235, Cb ~ 128, Cr ~ 128.
	y0 := raw[8]
	cb0 := raw[8+w*h]
	cr0 := raw[8+w*h+1]
	if y0 < 230 || y0 > 235 || cb0 < 126 || cb0 > 130 || cr0 < 126 || cr0 > 130 {
		t.Fatalf("white NV12 = (Y=%d, Cb=%d, Cr=%d), want (~235, ~128, ~128)", y0, cb0, cr0)
	}
}

func TestDemoNV12Picture(t *testing.T) {
	p0 := demoNV12Picture(640, 480, 0)
	p1 := demoNV12Picture(640, 480, 1)
	if p0.YStride != 640 || p0.CStride != 640 {
		t.Fatalf("strides = %d/%d, want 640/640", p0.YStride, p0.CStride)
	}
	if len(p0.Y) != 640*480 || len(p0.CbCr) != 640*240 {
		t.Fatalf("sizes = Y:%d UV:%d, want %d/%d", len(p0.Y), len(p0.CbCr), 640*480, 640*240)
	}
	if bytes.Equal(p0.Y, p1.Y) || bytes.Equal(p0.CbCr, p1.CbCr) {
		t.Fatalf("expected distinct moving frames for n=0 and n=1")
	}
}

func TestHWDemoListIncludesAurora(t *testing.T) {
	var buf bytes.Buffer
	env := Env{Out: &buf}
	if err := hwDemo(context.Background(), env, nil, nil, []string{"list"}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"media", "ane", "usb", "dpext0", "hvc1", "S2R", "cpu, memory, storage, power, kbdlight, display, media, ane, usb, gpu"} {
		if !strings.Contains(out, want) {
			t.Errorf("hw demo list missing %q:\n%s", want, out)
		}
	}
}

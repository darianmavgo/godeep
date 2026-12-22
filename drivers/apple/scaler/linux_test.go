//go:build linux && omarchy

package scaler

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The same engine under Linux, on this Mac:
//
//	go test -tags omarchy -run TestLinuxReferences -v ./drivers/apple/scaler
func TestLinuxReferences(t *testing.T) {
	node := ""
	names, _ := filepath.Glob("/sys/class/video4linux/*/name")
	for _, n := range names {
		if b, _ := os.ReadFile(n); strings.TrimSpace(string(b)) == "apple-scaler" {
			node = "/dev/" + filepath.Base(filepath.Dir(n))
		}
	}
	if node == "" {
		t.Skip("no apple-scaler device")
	}
	fourcc := [...]string{BGRA: "BA24", NV12: "NV12", P010: "P010"}
	for i, r := range references {
		src, dst := testPicture(r.from, r.w, r.h, r.color), newPicture(r.to, r.w, r.h, r.color)
		from, _ := newSurface(r.from, r.w, r.h)
		to, _ := newSurface(r.to, r.w, r.h)
		raw := make([]byte, from.size)
		if err := from.copyPicture(raw, src, false); err != nil {
			t.Fatal(err)
		}
		in, out := filepath.Join(t.TempDir(), "in"), filepath.Join(t.TempDir(), "out")
		if err := os.WriteFile(in, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		enc, quant := map[uint8]string{1: "709", 6: "601", 9: "bt2020"}[r.color.Matrix], "lim-range"
		if r.color.Full {
			quant = "full-range"
		}
		format := func(f Format) string {
			s := fmt.Sprintf("width=%d,height=%d,pixelformat=%s,colorspace=rec709", r.w, r.h, fourcc[f])
			if f != BGRA {
				s += ",ycbcr=" + enc + ",quantization=" + quant
			}
			return s
		}
		b, err := exec.Command("v4l2-ctl", "-d", node, "--set-fmt-video-out", format(r.from), "--set-fmt-video", format(r.to),
			"--get-fmt-video", "--get-fmt-video-out",
			"--stream-out-mmap=1", "--stream-mmap=1", "--stream-count=1", "--stream-from="+in, "--stream-to="+out).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		made, err := os.ReadFile(out)
		if err != nil || len(made) != to.size {
			t.Fatalf("%d bytes, want %d: %v\n%s", len(made), to.size, err, b)
		}
		if err := to.copyPicture(made, dst, true); err != nil {
			t.Fatal(err)
		}
		off, err := check(src, dst)
		t.Logf("%d: %s to %s: %.2f from the formula, %s, %v", i, fourcc[r.from], fourcc[r.to], off, sum(dst), err)
		if off > maxMean {
			t.Errorf("that is too far; the formats were\n%s", b)
		}
		if sum(dst) != r.sum {
			t.Errorf("the reference is %s", r.sum)
		}
	}
}

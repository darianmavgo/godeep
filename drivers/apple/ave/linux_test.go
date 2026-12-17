//go:build linux && omarchy

package ave

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The same encoder under Linux, on this Mac; ffmpeg decodes what it wrote:
//
//	go test -tags omarchy -run TestLinuxReferences -v ./drivers/apple/ave
func TestLinuxReferences(t *testing.T) {
	node := ""
	names, _ := filepath.Glob("/sys/class/video4linux/*/name")
	for _, n := range names {
		if b, _ := os.ReadFile(n); strings.TrimSpace(string(b)) == "apple-ave" {
			node = "/dev/" + filepath.Base(filepath.Dir(n))
		}
	}
	if node == "" {
		t.Skip("no apple-ave device")
	}
	for _, r := range references {
		p, err := r.in.resolve()
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		plain, out := filepath.Join(dir, "plain"), filepath.Join(dir, "out.h264")
		var raw []byte // packed: v4l2-ctl adds the stride
		for n := 0; n < r.pictures; n++ {
			pic := testPicture(p.w, p.h, n)
			raw = append(append(raw, pic.Y...), pic.CbCr...)
		}
		if err := os.WriteFile(plain, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		profile := map[Profile]int{Baseline: 0, Main: 2, High: 4}[r.in.Profile]
		// The frame rate and the controls must be set on the file handle that encodes.
		b, err := exec.Command("v4l2-ctl", "-d", node,
			"--set-fmt-video-out", fmt.Sprintf("width=%d,height=%d,pixelformat=NV12", p.w, p.h), "--set-fmt-video", "pixelformat=H264",
			"--set-output-parm", fmt.Sprintf("%g", float64(p.fpsNum)/float64(p.fpsDen)),
			"--set-ctrl", fmt.Sprintf("video_b_frames=0,video_gop_size=%d,h264_profile=%d,constant_quality=%d", r.in.GOP, profile, r.in.Quality),
			"--stream-out-mmap=3", "--stream-mmap=3", fmt.Sprintf("--stream-count=%d", r.pictures),
			"--stream-from="+plain, "--stream-to="+out).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		file, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		psnr, err := exec.Command("ffmpeg", "-hide_banner", "-i", out, "-f", "rawvideo", "-pix_fmt", "nv12", "-s", fmt.Sprintf("%dx%d", p.w, p.h),
			"-i", plain, "-lavfi", "[0:v]format=nv12[a];[a][1:v]psnr", "-f", "null", "-").CombinedOutput()
		if err != nil {
			t.Fatalf("ffmpeg: %v: %s", err, psnr)
		}
		line := string(psnr)
		if i := strings.LastIndex(line, "PSNR"); i >= 0 {
			line, _, _ = strings.Cut(line[i:], "\n")
		}
		sum := sha256.Sum256(file)
		got := hex.EncodeToString(sum[:])
		t.Logf("%+v: %d bytes, %s, %s", r.in, len(file), got, line)
		if got != r.sum {
			t.Errorf("the reference is %q", r.sum)
		}
	}
}

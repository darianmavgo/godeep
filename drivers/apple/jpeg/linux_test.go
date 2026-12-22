//go:build linux && omarchy

package jpeg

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

// The same engines under Linux, on this Mac:
//
//	go test -tags omarchy -run TestLinuxReferences -v ./drivers/apple/jpeg
func TestLinuxReferences(t *testing.T) {
	var nodes []string
	names, _ := filepath.Glob("/sys/class/video4linux/*/name")
	for _, n := range names {
		if b, _ := os.ReadFile(n); strings.TrimSpace(string(b)) == "apple-jpeg" {
			nodes = append(nodes, "/dev/"+filepath.Base(filepath.Dir(n)))
		}
	}
	if len(nodes) == 0 {
		t.Skip("no apple-jpeg device")
	}
	for _, node := range nodes {
		for _, r := range references {
			p := testPicture(r.w, r.h, r.is422)
			l, err := p.layout()
			if err != nil {
				t.Fatal(err)
			}
			raw := make([]byte, l.size)
			l.store(raw, p)
			in, out := filepath.Join(t.TempDir(), "in"), filepath.Join(t.TempDir(), "out.jpg")
			if err := os.WriteFile(in, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			format := "NV12"
			if r.is422 {
				format = "NV16"
			}
			b, err := exec.Command("v4l2-ctl", "-d", node, "--set-ctrl", fmt.Sprintf("compression_quality=%d", r.quality),
				"--set-fmt-video-out", fmt.Sprintf("width=%d,height=%d,pixelformat=%s", r.w, r.h, format),
				"--stream-out-mmap=1", "--stream-mmap=1", "--stream-count=1", "--stream-from="+in, "--stream-to="+out).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, b)
			}
			file, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			psnr, err := check(file, p)
			if err != nil {
				t.Fatalf("%s %dx%d, %d bytes: %v", node, r.w, r.h, len(file), err)
			}
			sum := sha256.Sum256(file)
			got := hex.EncodeToString(sum[:])
			t.Logf("%s %dx%d: %d bytes, %.1f dB, %s", node, r.w, r.h, len(file), psnr, got)
			if got != r.sum {
				t.Errorf("%dx%d: the reference is %s", r.w, r.h, r.sum)
			}
		}
	}
}

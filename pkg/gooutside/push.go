package gooutside

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// USBAddr is godeep's gooutside on a USB-C cable: the Mac's USB gadget
// address (drivers/apple/dwc3 GadgetAddr) and DefaultPort.
const USBAddr = "169.254.15.15:5640"

// The Mac's latest boot slot (docs/mac/DevStation.md): m1n1 loads the
// kernel from here when godeep/latest.bin is the boot partition's
// m1n1/boot.bin (tools/omarchy/native.sh).
const (
	SlotImage = "GODEEPDATA:/godeep/latest/Image.gz"
	SlotInfo  = "GODEEPDATA:/godeep/latest/info.txt"
)

// PushResult is what Push sent.
type PushResult struct {
	Image, Gzipped int // bytes
	Took           time.Duration
}

// Push puts a kernel Image (or Image.gz) in the peer's latest boot slot,
// with an info.txt beside it that keeps the old one's bootargs line
// (native.sh -P reads it). from says where it came from (a host name).
// The next boot of the latest slot runs it.
func (c *Client) Push(ctx context.Context, img []byte, built time.Time, from string) (PushResult, error) {
	gz, raw, err := GzipImage(img)
	if err != nil {
		return PushResult{}, err
	}
	bootargs := ""
	if old, err := c.Exec(ctx, "cat "+SlotInfo); err == nil {
		for _, l := range strings.Split(string(old), "\n") {
			if strings.HasPrefix(l, "bootargs: ") {
				bootargs = strings.TrimPrefix(l, "bootargs: ")
			}
		}
	}
	info := fmt.Sprintf("built: %s\nrev: pushed from %s at %s\nbootargs: %s\nimage: %d bytes, Image.gz %d bytes, sha256 %x\ndtb: (unchanged)\n",
		built.Format("2006-01-02 15:04:05"), from, time.Now().Format("2006-01-02 15:04:05"), bootargs, raw, len(gz), sha256.Sum256(gz))
	start := time.Now()
	if err := c.Put(ctx, SlotImage, bytes.NewReader(gz), int64(len(gz))); err != nil {
		return PushResult{}, err
	}
	res := PushResult{Image: raw, Gzipped: len(gz), Took: time.Since(start)}
	if err := c.Put(ctx, SlotInfo, strings.NewReader(info), int64(len(info))); err != nil {
		return res, err
	}
	return res, nil
}

// Reboot asks the peer to reboot. The link goes down with it, so it
// doesn't wait for an answer.
func (c *Client) Reboot(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c.Exec(rctx, "reboot")
}

// GzipImage returns an arm64 kernel Image gzipped (as given if it already
// is) and its uncompressed size.
func GzipImage(b []byte) ([]byte, int, error) {
	img := b
	gzipped := len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b
	if gzipped {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, 0, err
		}
		if img, err = io.ReadAll(io.LimitReader(zr, MaxPut)); err != nil {
			return nil, 0, err
		}
	}
	if len(img) < 64 || string(img[0x38:0x3c]) != "ARM\x64" {
		return nil, 0, errors.New("not an arm64 kernel Image (make image BOARD=applem1)")
	}
	if gzipped {
		return b, len(img), nil
	}
	var out bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	zw.Write(b)
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	return out.Bytes(), len(b), nil
}

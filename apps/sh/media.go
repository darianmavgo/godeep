package sh

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"strings"
	"time"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
	"github.com/darianmavgo/puremedia/pic"
)

func init() {
	builtins["view"] = builtin{
		"view PATH: pure-Go media viewer (PNG, JPEG, animated GIF, WAV waveform) on gpu.Display",
		viewCmd,
	}
}

func viewCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: view PATH (PNG, JPEG, GIF, WAV)")
	}
	f, rel, err := openPath(ctx, env, args[0])
	if err != nil {
		return err
	}
	data, err := fs.ReadFile(f, rel)
	if err != nil {
		return err
	}

	disp, _, err := findDisplay(env)
	if err != nil {
		// Headless fallback: print media metadata.
		return describeMedia(env, args[0], data)
	}

	var keys <-chan byte
	if env.TTY != nil {
		raw, release, err := env.TTY.Raw()
		if err == nil {
			defer release()
			keys = raw
		}
	}

	// 1. WAV audio (RIFF....WAVE): render waveform + metadata.
	if len(data) >= 44 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return showWAV(ctx, disp, keys, args[0], data)
	}

	// 2. Animated GIF.
	if len(data) >= 6 && (string(data[0:6]) == "GIF89a" || string(data[0:6]) == "GIF87a") {
		g, err := gif.DecodeAll(bytes.NewReader(data))
		if err == nil && len(g.Image) > 0 {
			return showGIF(ctx, disp, keys, args[0], g)
		}
	}

	// 3. Static image (PNG, JPEG, single-frame GIF).
	img, format, err := pic.Decode(data)
	if err != nil {
		return fmt.Errorf("view %s: %w", args[0], err)
	}
	return showImage(ctx, disp, keys, fmt.Sprintf("%s (%s %dx%d) — q/Esc to exit", args[0], format, img.Bounds().Dx(), img.Bounds().Dy()), img)
}

func describeMedia(env Env, name string, data []byte) error {
	if len(data) >= 44 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		ch := binary.LittleEndian.Uint16(data[22:24])
		rate := binary.LittleEndian.Uint32(data[24:28])
		bits := binary.LittleEndian.Uint16(data[34:36])
		fmt.Fprintf(env.out(), "%s: WAV %d Hz, %d ch, %d-bit (%d bytes)\n", name, rate, ch, bits, len(data))
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("view %s: %w", name, err)
	}
	fmt.Fprintf(env.out(), "%s: %s %dx%d (%d bytes)\n", name, format, cfg.Width, cfg.Height, len(data))
	return nil
}

func showImage(ctx context.Context, disp gpu.Display, keys <-chan byte, title string, img image.Image) error {
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	gpu.Fill(surf, surf.Bounds(), bg)
	drawScaledImage(surf, img, image.Rect(0, 28, size.X, size.Y))
	drawMediaHeader(surf, title)
	_ = surf.Present(ctx, surf.Bounds())

	return waitMediaQuit(ctx, keys)
}

func showGIF(ctx context.Context, disp gpu.Display, keys <-chan byte, name string, g *gif.GIF) error {
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	title := fmt.Sprintf("%s (GIF %d frames) — q/Esc to exit", name, len(g.Image))
	viewRect := image.Rect(0, 28, size.X, size.Y)

	for i := 0; ; i = (i + 1) % len(g.Image) {
		gpu.Fill(surf, surf.Bounds(), bg)
		drawScaledImage(surf, g.Image[i], viewRect)
		drawMediaHeader(surf, title)
		_ = surf.Present(ctx, surf.Bounds())

		delay := time.Duration(g.Delay[i]) * 10 * time.Millisecond
		if delay < 20*time.Millisecond {
			delay = 80 * time.Millisecond
		}
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case b, ok := <-keys:
			t.Stop()
			if !ok || b == 'q' || b == 'Q' || b == 0x1b || b == 0x03 {
				return nil
			}
		case <-t.C:
		}
	}
}

func showWAV(ctx context.Context, disp gpu.Display, keys <-chan byte, name string, data []byte) error {
	ch := binary.LittleEndian.Uint16(data[22:24])
	rate := binary.LittleEndian.Uint32(data[24:28])
	bits := binary.LittleEndian.Uint16(data[34:36])

	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	waveCol := color.RGBA{0x7a, 0xa2, 0xf7, 0xff}
	midCol := color.RGBA{0x29, 0x2e, 0x42, 0xff}
	gpu.Fill(surf, surf.Bounds(), bg)

	title := fmt.Sprintf("%s (WAV %d Hz, %d ch, %d-bit) — q/Esc to exit", name, rate, ch, bits)
	drawMediaHeader(surf, title)

	// Draw 16-bit PCM waveform across the screen.
	midY := 28 + (size.Y-28)/2
	gpu.Fill(surf, image.Rect(16, midY, size.X-16, midY+1), midCol)
	pcm := data[44:]
	if bits == 16 && len(pcm) >= 2 {
		samples := len(pcm) / 2
		width := max(1, size.X-32)
		maxAmp := (size.Y - 80) / 2
		for x := 0; x < width; x++ {
			idx := (x * samples) / width
			s := int(int16(binary.LittleEndian.Uint16(pcm[idx*2 : idx*2+2])))
			h := (s * maxAmp) / 32768
			y0, y1 := midY, midY-h
			if y0 > y1 {
				y0, y1 = y1, y0
			}
			gpu.Fill(surf, image.Rect(16+x, y0, 17+x, y1+1), waveCol)
		}
	}
	_ = surf.Present(ctx, surf.Bounds())
	return waitMediaQuit(ctx, keys)
}

func drawMediaHeader(surf gpu.Surface, title string) {
	hdr := image.Rect(0, 0, surf.Bounds().Dx(), 28)
	gpu.Fill(surf, hdr, color.RGBA{0x16, 0x16, 0x1e, 0xff})
	if f, err := font.UI(14); err == nil {
		f.String(surf.Pix(), surf.Stride(), hdr, 10, 6, title, font.Regular, color.RGBA{0xc0, 0xca, 0xf5, 0xff})
	}
}

func drawScaledImage(surf gpu.Surface, img image.Image, dst image.Rectangle) {
	sb := img.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 || dst.Empty() {
		return
	}
	dw, dh := dst.Dx(), dst.Dy()
	// Fit preserving aspect ratio.
	outW, outH := sw, sh
	if outW > dw || outH > dh {
		if sw*dh > sh*dw {
			outW = dw
			outH = max(1, sh*dw/sw)
		} else {
			outH = dh
			outW = max(1, sw*dh/sh)
		}
	}
	ox := dst.Min.X + (dw-outW)/2
	oy := dst.Min.Y + (dh-outH)/2

	pix := surf.Pix()
	stride := surf.Stride()
	for y := 0; y < outH; y++ {
		sy := sb.Min.Y + (y*sh)/outH
		row := pix[(oy+y)*stride:]
		for x := 0; x < outW; x++ {
			sx := sb.Min.X + (x*sw)/outW
			r, g, b, _ := img.At(sx, sy).RGBA()
			p := row[4*(ox+x) : 4*(ox+x)+4]
			p[0] = uint8(b >> 8)
			p[1] = uint8(g >> 8)
			p[2] = uint8(r >> 8)
			p[3] = 0xff
		}
	}
}

func waitMediaQuit(ctx context.Context, keys <-chan byte) error {
	if keys == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-keys:
			if !ok || b == 'q' || b == 'Q' || b == 0x1b || b == 0x03 {
				return nil
			}
		}
	}
}

// Unused import guard for strings in future media extensions.
var _ = strings.TrimSpace

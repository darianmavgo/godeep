package sh

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/widget/material"

	"godeep/apps/gomium"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"github.com/darianmavgo/puremedia/h26x"
	"github.com/darianmavgo/puremedia/vp9"
	"github.com/darianmavgo/puremedia/vp9/clips"
	"github.com/darianmavgo/puremedia/vp9/soft"
	"github.com/darianmavgo/puremedia/yuv"
)

// testVP9 measures VP9 in software, without a sound and without the hardware
// decoder: how long a picture of 1920x1080 takes on one core and on all, and
// whether a Gomium window that has the screen shows 30 and 60 of them a second,
// in the mode chromium162. Each picture's checksum has to be right.
func testVP9(ctx context.Context, env Env) error {
	return onDesktop(ctx, env, 120*time.Second, (*deskTest).vp9)
}

func (t *deskTest) vp9() error {
	var clip h26x.Clip
	for _, c := range clips.All {
		if c.Name == "1080p" {
			clip = c
		}
	}
	packets, err := vp9.Packets(clip.Data)
	if err != nil {
		return err
	}
	for _, workers := range []int{1, runtime.GOMAXPROCS(0)} {
		took, err := timeVP9(t.ctx, t.env, packets, clip.Sums, workers)
		if err != nil {
			return err
		}
		t.note("1080p on %d cores: %.1f ms a picture", workers, took.Seconds()*1000)
	}

	const secs = 21 // the player and the window each tell their pace every 10
	rates := []int{30, 60}
	page := `<!doctype html><title>VP9</title><style>body{margin:0;background:#000;overflow:hidden}video{display:block;width:100vw;height:100vh}</style><body><script>
function play(rates) {
	const v = document.createElement("video");
	v.muted = true;
	v.src = "vp9-" + rates[0] + ".webm";
	v.onended = v.onerror = () => { v.remove(); if (rates.length > 1) play(rates.slice(1)); };
	document.body.append(v);
	v.play();
}
play([30, 60]);
</script>`
	if err := writeShellFile(t.ctx, t.env, "ram:/vp9.html", []byte(page)); err != nil {
		return err
	}
	for _, r := range rates {
		if err := writeShellFile(t.ctx, t.env, fmt.Sprintf("ram:/vp9-%d.webm", r), webmOf(packets, r, secs)); err != nil {
			return err
		}
	}
	env := t.dk.env
	env.Log = klog.New(nil, 64<<10) // of this window only
	if pageVP9(t.ctx, env) {
		t.note("the hardware decoder is turned on for pages (vp9): this isn't software's pace")
	}
	err = openGomiumWindow(t.ctx, env, "file:///ram/vp9.html", &gomium.CLIOptions{Mode: "chromium162"}, func(_ context.Context, name string, mk func(*material.Theme, func()) GioApp) error {
		return t.dk.openGioApp(name, mk)
	}, nil)
	if err != nil {
		return err
	}
	pace := func(i int) []string { return vp9Pace.FindStringSubmatch(lastPace(string(env.Log.Bytes()), i)) }
	for i := range rates {
		if err := t.eventually(fmt.Sprintf("video at %d pictures a second", rates[i]), (secs+15)*time.Second, func() bool {
			return strings.Count(string(env.Log.Bytes()), " pictures a second") >= 2*(i+1)
		}); err != nil {
			return fmt.Errorf("%w; the log: %s", err, env.Log.Bytes())
		}
	}
	t.wait(500 * time.Millisecond)
	var all error
	for i, r := range rates {
		m := pace(i)
		if m == nil {
			return fmt.Errorf("no pace of the video at %d a second; the log: %s", r, env.Log.Bytes())
		}
		got, _ := strconv.ParseFloat(m[1], 64)
		t.note("at %d a second: %s", r, m[0])
		if got < 0.95*float64(r) {
			all = errors.Join(all, fmt.Errorf("%.1f pictures a second of %d", got, r))
		}
	}
	for l := range strings.Lines(string(env.Log.Bytes())) {
		if _, s, ok := strings.Cut(l, "gomium: window: "); ok {
			t.note("window: %s", strings.TrimSpace(s))
		}
	}
	return all
}

var vp9Pace = regexp.MustCompile(`([0-9.]+) pictures a second, [0-9]+ left out, one up for [0-9]+ ms at most`)

// lastPace is the second line about the pace of the i-th video in a log.
func lastPace(log string, i int) string {
	n := 0
	for l := range strings.Lines(log) {
		if strings.Contains(l, " pictures a second") {
			if n == 2*i+1 {
				return l
			}
			n++
		}
	}
	return ""
}

// timeVP9 decodes packets on some goroutines, and gives the time a picture
// takes, which is that of making it NV12 too.
func timeVP9(ctx context.Context, env Env, packets [][]byte, sums []h26x.Sum, workers int) (took time.Duration, err error) {
	child := env.Table.Spawn(ctx, 0, proc.Spec{Name: "vp9", Main: func(ctx context.Context, p *proc.Proc) error {
		var im yuv.Image
		n := 0
		var summing time.Duration
		d := soft.Decoder{Show: func(pic *soft.Picture) error {
			pic.Fill(&im)
			t0 := time.Now()
			if s := (h26x.Sum{Y: crc32.ChecksumIEEE(im.Y), CbCr: crc32.ChecksumIEEE(im.CbCr)}); n >= len(sums) || s != sums[n] {
				return fmt.Errorf("picture %d is wrong", n)
			}
			summing += time.Since(t0)
			n++
			return ctx.Err()
		}}
		if workers > 1 {
			d.Run = func(n int, f func(int)) {
				var next atomic.Int32
				var left sync.WaitGroup
				work := func(context.Context) {
					defer left.Done()
					for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
						f(i)
					}
				}
				for range min(workers, n) - 1 {
					left.Add(1)
					if !p.Go(work) {
						left.Done()
					}
				}
				left.Add(1)
				work(ctx)
				left.Wait()
			}
		}
		t0 := time.Now()
		for _, b := range packets {
			if err := d.Decode(b); err != nil {
				return err
			}
		}
		if n != len(sums) {
			return fmt.Errorf("%d pictures of %d", n, len(sums))
		}
		took = (time.Since(t0) - summing) / time.Duration(n)
		return nil
	}})
	return took, child.Wait(ctx)
}

// webmOf is a WebM file of VP9 packets of 1920x1080, over and over for secs
// seconds. The first is a key picture, and each brings one to show.
func webmOf(packets [][]byte, rate, secs int) []byte {
	element := func(id uint32, body ...[]byte) []byte {
		size := 0
		for _, b := range body {
			size += len(b)
		}
		out := binary.BigEndian.AppendUint32(nil, id)
		for out[0] == 0 {
			out = out[1:]
		}
		out = binary.BigEndian.AppendUint64(out, 1<<56|uint64(size))
		for _, b := range body {
			out = append(out, b...)
		}
		return out
	}
	number := func(id uint32, v int) []byte { return element(id, binary.BigEndian.AppendUint32(nil, uint32(v))) }
	length := binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(secs*1000)))
	segment := [][]byte{
		element(0x1549A966, number(0x2AD7B1, 1e6), element(0x4489, length)),
		element(0x1654AE6B, element(0xAE, number(0xD7, 1), number(0x73C5, 1), number(0x83, 1), element(0x86, []byte("V_VP9")),
			element(0xE0, number(0xB0, 1920), number(0xBA, 1080)))),
	}
	var cluster [][]byte
	var base int
	for i := range rate * secs {
		at := (i*1000 + rate/2) / rate
		b := packets[i%len(packets)]
		flags := byte(0)
		if i%len(packets) == 0 { // a key picture
			if cluster != nil {
				segment = append(segment, element(0x1F43B675, cluster...))
			}
			cluster, base, flags = [][]byte{number(0xE7, at)}, at, 0x80
		}
		head := []byte{0x81, byte((at - base) >> 8), byte(at - base), flags}
		cluster = append(cluster, element(0xA3, head, b))
	}
	segment = append(segment, element(0x1F43B675, cluster...))
	return append(element(0x1A45DFA3, element(0x4282, []byte("webm"))), element(0x18538067, segment...)...)
}

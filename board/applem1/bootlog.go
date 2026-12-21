//go:build godeep && arm64 && applem1

package applem1

import (
	"unsafe"

	"godeep/kernel/pstore"
)

// The boot log: breadcrumbs of this boot's steps from the first instruction
// on, for the Mac, which has no serial port. entry_arm64.s writes one
// letter per step (E entry, R relocated, H EL2, V VHE, 2 stays at EL2 with
// godeep.el2, L SCTLR reset, F device tree,
// X vectors, M MMU on, G Go runtime next); from Hwinit0 on, blog adds
// text lines. Every write goes straight back to memory (dc civac), so a
// warm reset (the watchdog) keeps it at BOOTLOG_CUR, and the next boot's
// entry code moves it to BOOTLOG_PREV. Shown:
//
//   - live on the framebuffer under the stage squares, until the console
//     exists (then on the console, which takes the screen over);
//   - the previous boot's log: on the next boot's screen at stage 1 (in
//     grey, from the bottom up), in its kernel log (dmesg, godeep/log.txt
//     on GODEEPDATA, not painted again on the console), and as
//     ram:/bootlog.prev.txt.

//go:nosplit
func bootlogHalf(base uint64) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(base))), pstore.BootLogSize)
}

// blog appends s to this boot's log, writes it back to memory and, until
// the console exists, draws it on the early screen. Boot core only.
//
//go:nosplit
func blog(s string) {
	lo, hi := pstore.BootLogAppend(bootlogHalf(BOOTLOG_CUR), s)
	for a := uint64(lo) &^ 63; a < uint64(hi); a += 64 {
		dcache_civac(BOOTLOG_CUR + a)
	}
	if console == nil {
		screenLog(s, false)
	} else {
		consoleLog(s)
	}
	if uartReady { // mirrored to the serial console when UART is ready
		for i := 0; i < len(s); i++ {
			uartPut(s[i])
		}
	}
}

// consoleLog prints a boot log line on the console (after NewBoard made it).
//
//go:noinline
func consoleLog(s string) {
	console.Write([]byte(s))
	consoleTape.Write([]byte(s))
}

// blogHex appends v in hex ("0x...", no leading zeros).
//
//go:nosplit
func blogHex(v uint64) {
	var b [18]byte
	i := len(b)
	for {
		i--
		d := byte(v & 0xf)
		if d < 10 {
			b[i] = '0' + d
		} else {
			b[i] = 'a' + d - 10
		}
		v >>= 4
		if v == 0 {
			break
		}
	}
	i--
	b[i] = 'x'
	i--
	b[i] = '0'
	blog(unsafe.String(&b[i], len(b)-i))
}

// blogDec appends v in decimal.
//
//go:nosplit
func blogDec(v uint64) {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = '0' + byte(v%10)
		v /= 10
		if v == 0 {
			break
		}
	}
	blog(unsafe.String(&b[i], len(b)-i))
}

// The early screen's text cursor (screenLog), and where this boot's text
// stops (the previous boot's log is drawn below).
var logX, logY, logBottom int

// fbCacheable is set once the final page tables map the framebuffer
// write-back. Before that, stores are Normal non-cacheable and the display
// sees them without a clean.
var fbCacheable bool

// cleanFBSpan writes back rows [y0,y1) so the display, which reads DRAM,
// sees what the CPU just stored in the cache. No-op until fbCacheable.
//
//go:nosplit
func cleanFBSpan(y0, y1 int) {
	if !fbCacheable || !screen.Valid() {
		return
	}
	if y0 < 0 {
		y0 = 0
	}
	if y1 > screen.Height {
		y1 = screen.Height
	}
	if y0 >= y1 || len(screen.Pix) == 0 {
		return
	}
	base := uint64(uintptr(unsafe.Pointer(&screen.Pix[0])))
	off := uint64(y0 * screen.Stride)
	n := uint64((y1 - y0) * screen.Stride)
	if off >= uint64(len(screen.Pix)) {
		return
	}
	if off+n > uint64(len(screen.Pix)) {
		n = uint64(len(screen.Pix)) - off
	}
	dcache_clean(base+off, n)
}

// fbFlush is the console's Framebuffer.Flush: same clean, for draws that
// happen after the console exists (the early screen uses cleanFBSpan).
func fbFlush(pix []byte) func(off, n int) {
	if len(pix) == 0 {
		return nil
	}
	base := uint64(uintptr(unsafe.Pointer(&pix[0])))
	nall := len(pix)
	return func(off, n int) {
		if off < 0 || n <= 0 || off >= nall {
			return
		}
		if off+n > nall {
			n = nall - off
		}
		dcache_clean(base+uint64(off), uint64(n))
	}
}

//go:nosplit
func logScale() int { return max(1, screen.Width/640) }

// screenLog draws s at the log cursor, below the stage squares, wrapping at
// the edge. prev draws in grey (the previous boot's log).
//
//go:nosplit
func screenLog(s string, prev bool) {
	if !screen.Valid() {
		return
	}
	sc := logScale()
	cw, lh := 6*sc, 10*sc
	left := screen.MarkSize() / 2
	if logY == 0 {
		_, y := screen.MarkOrigin(1)
		logX, logY = left, y+screen.MarkSize()+lh
	}
	y0 := logY - sc
	c := uint32(0xffffff)
	if prev {
		c = 0x808080
	}
	c = screenColor(c)
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' || logX+cw > screen.Width-left {
			logX, logY = left, logY+lh
			if s[i] == '\n' {
				continue
			}
		}
		if bottom := logBottom; logY+lh > screen.Height || (!prev && bottom > 0 && logY+lh > bottom) {
			cleanFBSpan(y0, logY+lh) // full: the console will show the rest
			return
		}
		// on its own background: the screen still shows whatever the
		// firmware drew (the Apple logo)
		screen.Rect(logX, logY-sc, logX+cw, logY+lh-sc, screenColor(0))
		screen.Text(logX, logY, sc, s[i:i+1], c)
		logX += cw
	}
	cleanFBSpan(y0, logY+lh)
}

//go:nosplit
func screenColor(rgb uint32) uint32 { return screen.Color(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb)) }

// screenPrevLog draws the end of the previous boot's log, in grey, in the
// bottom quarter of the screen (stage 1): when this boot hangs as early as
// the last one, its screen shows both.
//
//go:nosplit
func screenPrevLog() {
	text, _, ok := pstore.BootLogText(bootlogHalf(BOOTLOG_PREV))
	if !ok || !screen.Valid() {
		return
	}
	sc := logScale()
	left := screen.MarkSize() / 2
	perLine := (screen.Width - 2*left) / (6 * sc)
	lines := (screen.Height / 4) / (10 * sc)
	if perLine <= 0 || lines <= 1 {
		return
	}
	// the last `lines-1` screen lines' worth of text (approximately: long
	// lines wrap), after a heading
	keep := (lines - 1) * perLine
	if len(text) > keep {
		text = text[len(text)-keep:]
	}
	x, y := logX, logY
	logX, logY = left, screen.Height-lines*10*sc
	logBottom = logY
	screenLog("previous boot's log:\n", true)
	screenLog(unsafe.String(unsafe.SliceData(text), len(text)), true)
	logX, logY = x, y
}

// prevBootLog returns the previous boot's log as text ("" if none), for
// NewBoard to print and keep.
func prevBootLog() string {
	text, trunc, ok := pstore.BootLogText(bootlogHalf(BOOTLOG_PREV))
	if !ok {
		return ""
	}
	s := string(text)
	if trunc {
		s += "\n(truncated)"
	}
	return s
}

// curBootLog returns this boot's log so far.
func curBootLog() string {
	text, _, _ := pstore.BootLogText(bootlogHalf(BOOTLOG_CUR))
	return string(text)
}

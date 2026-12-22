package rtkit

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// The crash report: what RTKit firmware leaves in its crashlog buffer before
// it announces its crash (Linux's rtkit-crashlog.c). A header, then sections
// of {u32 fourcc, u32[2], u32 size with this header}, then a header again.

const (
	crashHeader = 0x434c4845 // 'CLHE'
	crashStr    = 0x43737472 // 'Cstr'
	crashVer    = 0x43766572 // 'Cver'
	crashMbox   = 0x436d6278 // 'Cmbx'
	crashTime   = 0x4374696d // 'Ctim'
	crashRegs   = 0x43726738 // 'Crg8'

	crashMax     = 64 << 10
	crashSection = 16
	crashLines   = 200
)

// CrashReport is a decoded crash report.
type CrashReport struct {
	Message string   // the panic text's first line
	Lines   []string // everything, for the log
}

// DecodeCrashlog reads a crash report. Firmware wrote it while crashing:
// nothing in it is trusted, and what can be read before damage is kept.
func DecodeCrashlog(b []byte) (CrashReport, error) {
	var r CrashReport
	le := binary.LittleEndian
	if len(b) < 32 || le.Uint32(b) != crashHeader {
		return r, fmt.Errorf("rtkit: no crash report there (% x)", b[:min(len(b), 16)])
	}
	if n := int(le.Uint32(b[8:])); n >= 32 && n < len(b) {
		b = b[:n]
	}
	add := func(format string, args ...any) {
		if len(r.Lines) < crashLines {
			r.Lines = append(r.Lines, fmt.Sprintf(format, args...))
		}
	}
	for off := 32; off+crashSection <= len(b); {
		kind, size := le.Uint32(b[off:]), int(le.Uint32(b[off+12:]))
		if kind == crashHeader {
			break
		}
		if size < crashSection || size > len(b)-off {
			add("damaged section %#x of %#x bytes at %#x", kind, size, off)
			break
		}
		s := b[off+crashSection : off+size]
		off += size
		switch {
		case kind == crashStr && len(s) > 4:
			for _, l := range strings.Split(text(s[4:]), "\n") {
				if l = strings.TrimSpace(l); l == "" {
					continue
				}
				if r.Message == "" {
					r.Message = l
				}
				add("%s", l)
			}
		case kind == crashVer && len(s) > 16:
			add("version %s", text(s[16:]))
		case kind == crashTime && len(s) >= 8:
			add("at %d ticks", le.Uint64(s))
		case kind == crashRegs && len(s) >= 0x350:
			reg := func(i int) uint64 { return le.Uint64(s[8+8*i:]) }
			add("pc %#x sp %#x psr %#x esr %#x far %#x", reg(32), reg(31), reg(33), le.Uint64(s[0x340:]), le.Uint64(s[0x330:]))
			for i := 0; i < 31; i += 4 {
				var l strings.Builder
				for j := i; j < min(i+4, 31); j++ {
					fmt.Fprintf(&l, " x%d=%#x", j, reg(j))
				}
				add("%s", l.String()[1:])
			}
		case kind == crashMbox && len(s) >= 28:
			add("mailbox history %d: %d messages", le.Uint32(s[16:]), (len(s)-28)/24)
		default:
			add("section %q, %d bytes", text(binary.BigEndian.AppendUint32(nil, kind)), len(s))
		}
	}
	return r, nil
}

// text is b up to its NUL, with anything unprintable replaced.
func text(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return strings.Map(func(c rune) rune {
		if c == '\n' || c >= ' ' && c < 0x7f {
			return c
		}
		return '.'
	}, string(b))
}

// SetCrashReader lets Run read the report of firmware that crashes: read
// returns up to n bytes at the coprocessor's address iova, nil if it can't.
// Call it before Run.
func (r *RTKit) SetCrashReader(read func(iova uint64, n int) []byte) { r.crashRead = read }

// crashed is the error for a crash announced with iova.
func (r *RTKit) crashed(iova uint64) error {
	err := fmt.Errorf("rtkit %s: coprocessor crashed (crashlog at iova %#x)", r.Name, iova)
	if r.crashRead == nil {
		return err
	}
	rep, derr := DecodeCrashlog(r.crashRead(iova, crashMax))
	if derr != nil {
		return fmt.Errorf("%w: %v", err, derr)
	}
	r.mu.Lock()
	out := r.syslogOut
	r.mu.Unlock()
	if out != nil {
		for _, l := range rep.Lines {
			out("crash: " + l)
		}
	}
	return fmt.Errorf("%w: %s", err, rep.Message)
}

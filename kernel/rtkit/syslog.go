package rtkit

import "strings"

// The syslog buffer is a ring of entries of 0x20+msgSize bytes: 8 bytes
// godeep doesn't use, a 24-byte context (the firmware's file:line), then
// the message (Linux's apple_rtkit_syslog_rx_log). A log message's low 8
// bits name the entry.
const syslogContext = 24

// syslogEntry decodes entry idx; ok is false when it lies outside buf.
func syslogEntry(buf []byte, idx, entries, msgSize int) (string, bool) {
	if idx < 0 || idx > entries || msgSize <= 0 {
		return "", false
	}
	off := idx*(0x20+msgSize) + 8
	if off+syslogContext+msgSize > len(buf) {
		return "", false
	}
	ctx := cstring(buf[off : off+syslogContext-1])
	msg := strings.TrimRight(cstring(buf[off+syslogContext:off+syslogContext+msgSize]), "\n")
	if ctx == "" {
		return msg, true
	}
	return ctx + ": " + msg, true
}

func cstring(b []byte) string {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.ToValidUTF8(string(b), "?")
}

// syslogLimit caps how many firmware syslog lines one coprocessor writes
// to the kernel log, so a chatty firmware can't flood it.
const syslogLimit = 500

// SetSyslog sends the firmware's syslog to f (Linux prints it with
// dev_info). Call it before Run.
func (r *RTKit) SetSyslog(f func(string)) { r.syslogOut = f }

// logSyslog prints the entry a syslog message names, if there is a sink.
func (r *RTKit) logSyslog(v uint64) {
	if r.syslogOut == nil {
		return
	}
	r.mu.Lock()
	b := r.buffers[EPSyslog]
	entries, size := r.syslog.entries, r.syslog.size
	r.syslogLines++
	n := r.syslogLines
	r.mu.Unlock()
	switch {
	case n > syslogLimit+1:
		return
	case n == syslogLimit+1:
		r.syslogOut("(more syslog not shown)")
		return
	case b == nil:
		return
	}
	if s, ok := syslogEntry(b.Bytes, int(field(v, 7, 0)), entries, size); ok {
		r.syslogOut(s)
	}
}

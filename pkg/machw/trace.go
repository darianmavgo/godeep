package machw

import (
	"context"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/dev"
)

// Trace is one driver line from the kernel log.
type Trace struct {
	BootID string
	TMS    int64  // milliseconds since boot, from the klog stamp
	Device string // pcie0, bt0, wlan0, …
	Line   string // the d.Logf line, including the device prefix
}

// DriverLinesSince returns driver lines in buf that start at absolute
// offset traced. buf[0] is absolute offset dropped (bytes the ring has
// discarded). next is the absolute offset just past buf, for the next call.
// A traced cursor that has fallen out of the ring reads what is still buffered.
func DriverLinesSince(buf []byte, dropped, traced int, devices map[string]bool) (lines []Trace, next int) {
	next = dropped + len(buf)
	if traced > next {
		traced = dropped
	}
	start := 0
	if traced > dropped {
		start = traced - dropped
	}
	if start > len(buf) {
		start = len(buf)
	}
	lines = parseDriverLines(string(buf[start:]), devices)
	return lines, next
}

// parseDriverLines reads klog text. A line is kept when the text after the
// "[seconds] " stamp begins with a known device name and ": ".
func parseDriverLines(text string, devices map[string]bool) []Trace {
	var out []Trace
	for _, line := range strings.Split(text, "\n") {
		if line == "" || line[0] != '[' {
			continue
		}
		end := strings.Index(line, "] ")
		if end < 2 {
			continue
		}
		var sec float64
		if _, err := fmt.Sscanf(line[1:end], "%f", &sec); err != nil {
			continue
		}
		msg := line[end+2:]
		colon := strings.Index(msg, ": ")
		if colon <= 0 {
			continue
		}
		dev := msg[:colon]
		if !devices[dev] {
			continue
		}
		out = append(out, Trace{
			TMS:    int64(sec*1000 + 0.5),
			Device: dev,
			Line:   msg,
		})
	}
	return out
}

// AppendTraces inserts lines. The returned map is the last line per device
// in this batch (later rows win).
func AppendTraces(ctx context.Context, db *sqlite3.Conn, bootID string, lines []Trace) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := EnsureSchema(db); err != nil {
		return nil, err
	}
	last := map[string]string{}
	if len(lines) == 0 {
		return last, nil
	}
	st, _, err := db.Prepare(`INSERT INTO hw_trace(boot_id, t_ms, device, line) VALUES(?,?,?,?)`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	for _, ln := range lines {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := bootID
		if ln.BootID != "" {
			id = ln.BootID
		}
		st.Reset()
		st.BindText(1, id)
		st.BindInt64(2, ln.TMS)
		st.BindText(3, ln.Device)
		st.BindText(4, ln.Line)
		if err := st.Exec(); err != nil {
			return nil, err
		}
		last[ln.Device] = ln.Line
	}
	return last, nil
}

// QueryTraces returns one boot's driver lines, oldest first. device "" is
// every device. bootID "" is the newest boot that has a line.
func QueryTraces(ctx context.Context, db *sqlite3.Conn, bootID, device string, limit int) ([]Trace, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := EnsureSchema(db); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 200
	}
	if bootID == "" {
		st, _, err := db.Prepare(`SELECT boot_id FROM hw_trace ORDER BY rowid DESC LIMIT 1`)
		if err != nil {
			return nil, err
		}
		if st.Step() {
			bootID = st.ColumnText(0)
		}
		st.Close()
		if bootID == "" {
			return nil, nil
		}
	}
	st, _, err := db.Prepare(`SELECT boot_id, t_ms, device, line FROM hw_trace
		WHERE boot_id = ? AND (? = '' OR device = ?)
		ORDER BY t_ms, rowid LIMIT ?`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	st.BindText(1, bootID)
	st.BindText(2, device)
	st.BindText(3, device)
	st.BindInt(4, limit)
	var out []Trace
	for st.Step() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, Trace{
			BootID: st.ColumnText(0),
			TMS:    st.ColumnInt64(1),
			Device: st.ColumnText(2),
			Line:   st.ColumnText(3),
		})
	}
	if err := st.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ApplyLastLines writes each device's last trace line onto its mac_hardware
// row. A device that is still starting keeps boot_status starting, including
// when an earlier boot had confirmed it. confirmed_at is left as it was.
func ApplyLastLines(db *sqlite3.Conn, ts, rev string, lines map[string]string, statuses []dev.Status) (int, error) {
	if len(lines) == 0 {
		return 0, nil
	}
	byName := map[string]dev.Status{}
	for _, st := range statuses {
		byName[st.Name] = st
	}
	upd, _, err := db.Prepare(`UPDATE mac_hardware SET
		last_boot_state = ?,
		last_boot_at = ?,
		last_boot_rev = ?,
		boot_status = CASE
			WHEN ? = 1 AND boot_status != 'failed' AND boot_status != 'wont_build' THEN 'starting'
			ELSE boot_status
		END
		WHERE id = ? AND (last_boot_state != ? OR (? = 1 AND boot_status != 'starting' AND boot_status != 'failed' AND boot_status != 'wont_build'))`)
	if err != nil {
		return 0, err
	}
	defer upd.Close()
	n := 0
	for name, line := range lines {
		st, ok := byName[name]
		if !ok {
			continue
		}
		starting := 0
		if st.State == dev.Starting {
			starting = 1
		}
		for _, id := range aliasTargets(st.Name, st.Compatible) {
			upd.Reset()
			upd.BindText(1, line)
			upd.BindText(2, ts)
			upd.BindText(3, rev)
			upd.BindInt(4, starting)
			upd.BindText(5, id)
			upd.BindText(6, line)
			upd.BindInt(7, starting)
			if err := upd.Exec(); err != nil {
				return n, err
			}
			n += int(db.Changes())
		}
	}
	return n, nil
}

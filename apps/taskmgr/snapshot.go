// Package taskmgr implements GoDeep's built-in Task Manager (CLI + Gio window).
package taskmgr

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"godeep/kernel/proc"
)

// SortKey selects the column used to order process rows.
type SortKey int

const (
	SortByPID SortKey = iota
	SortByName
	SortByGoroutines
)

// Row is a single process entry in the Task Manager table.
type Row struct {
	PID        int
	PPID       int
	Name       string
	State      string
	Goroutines int
	Killable   bool
}

// Collect builds a process list from table (optional) and a goroutine snapshot
// gs (if nil, proc.Snapshot() is called).
func Collect(table *proc.Table, gs []proc.Goroutine) []Row {
	if gs == nil {
		gs = proc.Snapshot()
	}
	type tally struct {
		n     int
		name  string
		state string
	}
	byPID := make(map[int]*tally)
	for _, g := range gs {
		t := byPID[g.PID]
		if t == nil {
			t = &tally{state: g.State}
			byPID[g.PID] = t
		}
		t.n++
		if t.name == "" {
			t.name = g.Labels["proc"]
		}
	}

	var rows []Row
	seen := make(map[int]bool)

	if t := byPID[-1]; t != nil {
		seen[-1] = true
		rows = append(rows, Row{
			PID:        -1,
			PPID:       -1,
			Name:       "[go runtime]",
			State:      "running",
			Goroutines: t.n,
		})
	}
	if t := byPID[0]; t != nil {
		seen[0] = true
		rows = append(rows, Row{
			PID:        0,
			PPID:       -1,
			Name:       "[kernel]",
			State:      "running",
			Goroutines: t.n,
		})
	}

	if table != nil {
		for _, p := range table.List() {
			seen[p.PID] = true
			n := 0
			if t := byPID[p.PID]; t != nil {
				n = t.n
			}
			st := p.State()
			rows = append(rows, Row{
				PID:        p.PID,
				PPID:       p.PPID,
				Name:       p.Name,
				State:      st,
				Goroutines: n,
				Killable:   p.PID > 0 && st == "running",
			})
		}
	}

	// Include any PIDs seen in goroutine labels that are not in table.
	var extra []int
	for pid := range byPID {
		if !seen[pid] {
			extra = append(extra, pid)
		}
	}
	sort.Ints(extra)
	for _, pid := range extra {
		t := byPID[pid]
		name := t.name
		if name == "" {
			name = fmt.Sprintf("pid-%d", pid)
		}
		state := "orphaned"
		if table == nil {
			state = t.state
			if state == "" {
				state = "running"
			}
		}
		rows = append(rows, Row{
			PID:        pid,
			PPID:       -1,
			Name:       name,
			State:      state,
			Goroutines: t.n,
			Killable:   table != nil && pid > 0,
		})
	}

	return rows
}

// FilterAndSort returns a new slice of rows matching query (case-insensitive
// substring on PID, Name, or State) sorted by key and direction.
func FilterAndSort(rows []Row, query string, key SortKey, desc bool) []Row {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		if q != "" {
			pidStr := strconv.Itoa(r.PID)
			if !strings.Contains(strings.ToLower(r.Name), q) &&
				!strings.Contains(strings.ToLower(r.State), q) &&
				!strings.Contains(pidStr, q) {
				continue
			}
		}
		out = append(out, r)
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		var less bool
		switch key {
		case SortByName:
			an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if an != bn {
				less = an < bn
			} else {
				less = a.PID < b.PID
			}
		case SortByGoroutines:
			if a.Goroutines != b.Goroutines {
				less = a.Goroutines < b.Goroutines
			} else {
				less = a.PID < b.PID
			}
		default: // SortByPID
			less = a.PID < b.PID
		}
		if desc {
			return !less
		}
		return less
	})
	return out
}

// FormatTable writes rows as an aligned PID / NAME / STATE / GOROUTINES table.
func FormatTable(w io.Writer, rows []Row) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "PID\tNAME\tSTATE\tGOROUTINES"); err != nil {
		return err
	}
	for _, r := range rows {
		pidStr := strconv.Itoa(r.PID)
		if r.PID < 0 {
			pidStr = "-"
		}
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%d\n", pidStr, r.Name, r.State, r.Goroutines); err != nil {
			return err
		}
	}
	return tw.Flush()
}

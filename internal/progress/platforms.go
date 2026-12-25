package progress

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// PlatformCap is one row of the comparison: a capability macOS, Linux and
// Windows 11 do or don't have, and whether godeep has it. yes, partial
// or no. When the three desktops are all yes, godeep should be too
// (the platform_gaps view). Native is the day it was first seen working on
// the Mac, empty if it never was: "yes" alone means the code is there.
type PlatformCap struct {
	Capability, Area    string
	MacOS, Linux, Win11 string
	GoDeep, Notes       string
	Native              string
}

// The seed is inserted with OR IGNORE, so a later `progress platform set`
// is kept. A new capability is a new row here.
var platformSeed = []PlatformCap{
	{"clock", "tray", "yes", "yes", "yes", "yes", "The bar draws the time. Clicking it opens the clock menu.", ""},
	{"calendar", "tray", "yes", "yes", "yes", "yes", "The clock menu draws the month, Monday first, with today marked.", ""},
	{"volume", "tray", "yes", "yes", "yes", "partial", "A volume menu and software gain. Volume resets each boot. The speakers have not been heard on the Mac.", ""},
	{"mute", "tray", "yes", "yes", "yes", "partial", "Mute is in the volume menu and on F10. Playback has not been heard on the Mac.", ""},
	{"network menu", "tray", "yes", "yes", "yes", "partial", "Wi-Fi status and Leave. The menu does not list scan results.", ""},
	{"bluetooth menu", "tray", "yes", "yes", "yes", "partial", "The pill opens a menu; Open Bluetooth opens the devices window.", ""},
	{"battery", "tray", "yes", "yes", "yes", "yes", "Percent, charge and lid, from the SMC when it is up.", ""},
	{"notifications", "tray", "yes", "yes", "yes", "no", "Nothing posts notifications, so there is no list to open.", ""},
	{"do not disturb", "tray", "yes", "yes", "yes", "partial", "F6 toggles quiet. Quiet resets each boot. There is no notification stream for it to suppress.", ""},
	{"now playing", "tray", "yes", "yes", "yes", "partial", "A player pill while something is loaded. Audio has not been heard on the Mac.", ""},
	{"power menu", "tray", "yes", "yes", "yes", "yes", "Shut down, restart, and leave the desktop.", ""},
	{"tray icons", "tray", "yes", "yes", "yes", "partial", "Pills for godeep's own devices. Other programs cannot add an icon.", ""},
	{"brightness keys", "keys", "yes", "yes", "yes", "partial", "F1 and F2 call the panel. Fn keeps them as F-keys. Not confirmed on this boot.", ""},
	{"window overview", "keys", "yes", "yes", "yes", "partial", "F3 lists windows and a click focuses one. It is not a zoomed overview.", ""},
	{"search", "keys", "yes", "yes", "yes", "partial", "F4 opens the system panel. It does not search files.", ""},
	{"dictation key", "keys", "yes", "partial", "yes", "no", "F5 is the microphone key. The microphone array has no driver. Linux does not always have this key.", ""},
	{"media previous", "keys", "yes", "yes", "yes", "partial", "F7 calls the player. Not heard on the Mac.", ""},
	{"media play pause", "keys", "yes", "yes", "yes", "partial", "F8 calls the player. Not heard on the Mac.", ""},
	{"media next", "keys", "yes", "yes", "yes", "partial", "F9 calls the player. Not heard on the Mac.", ""},
	{"volume keys", "keys", "yes", "yes", "yes", "partial", "F11 and F12 change the software volume. Not heard on the Mac.", ""},
	{"fn chooses F-keys", "keys", "yes", "partial", "no", "yes", "Fn held leaves F1–F12 as F-keys and turns the arrows into home, end and page. macOS does this; Windows does not.", ""},
	{"music playback", "media", "yes", "yes", "yes", "partial", "player plays 48 kHz stereo wav and mp3 through the speaker card. Not heard on the Mac.", ""},
	{"video playback", "media", "yes", "yes", "yes", "no", "mp4, webm and pictures are named in the playlist. No decoder plays them.", ""},
	{"media player", "media", "yes", "yes", "yes", "partial", "The player command and the function keys share one transport. Volume and quiet reset each boot.", ""},
	{"app menu", "desktop", "yes", "yes", "yes", "yes", "The system panel lists every app.", ""},
	{"workspaces", "desktop", "yes", "yes", "yes", "yes", "Ten workspaces, from the bar or Super+number.", ""},
	{"terminal", "desktop", "yes", "yes", "yes", "yes", "The shell in a window.", ""},
	{"web browser", "desktop", "yes", "yes", "yes", "partial", "Gomium. It is not a full browser.", ""},
	{"clipboard", "desktop", "yes", "yes", "yes", "yes", "Copy and paste, including the host clipboard when one is connected.", ""},
	{"file manager", "desktop", "yes", "yes", "yes", "partial", "The shell and Gomium open files. There is no spatial file window.", ""},
	{"keyboard backlight", "desktop", "yes", "partial", "no", "partial", "kbdlight and the battery menu. The 2021 function row has no backlight keys. Not confirmed on this boot.", ""},
}

func seedPlatforms(db *sqlite3.Conn) error {
	for _, row := range slices.Concat(platformSeed, osSeed) {
		err := execSQL(db, `INSERT OR IGNORE INTO platform_caps
			(capability, area, macos, linux, win11, godeep, notes)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			row.Capability, row.Area, row.MacOS, row.Linux, row.Win11, row.GoDeep, row.Notes)
		if err != nil {
			return err
		}
		if row.Native == "" {
			continue
		}
		if err := execSQL(db, `INSERT OR IGNORE INTO platform_seen (capability, native) VALUES (?, ?)`, row.Capability, row.Native); err != nil {
			return err
		}
	}
	return nil
}

func platformList(db *sqlite3.Conn) ([]PlatformCap, error) {
	var n int
	err := query(db, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'platform_caps'`, nil, func(st *sqlite3.Stmt) {
		n = st.ColumnInt(0)
	})
	if err != nil || n == 0 {
		return nil, err
	}
	// A database from before 2026-12-24 has no platform_seen.
	seen := map[string]string{}
	err = query(db, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'platform_seen'`, nil, func(st *sqlite3.Stmt) {
		n = st.ColumnInt(0)
	})
	if err == nil && n > 0 {
		err = query(db, `SELECT capability, native FROM platform_seen`, nil, func(st *sqlite3.Stmt) {
			seen[st.ColumnText(0)] = st.ColumnText(1)
		})
	}
	if err != nil {
		return nil, err
	}
	var out []PlatformCap
	err = query(db, `SELECT capability, area, macos, linux, win11, godeep, notes
		FROM platform_caps ORDER BY area, capability`, nil, func(st *sqlite3.Stmt) {
		out = append(out, PlatformCap{
			Capability: st.ColumnText(0), Area: st.ColumnText(1),
			MacOS: st.ColumnText(2), Linux: st.ColumnText(3), Win11: st.ColumnText(4),
			GoDeep: st.ColumnText(5), Notes: st.ColumnText(6),
			Native: seen[st.ColumnText(0)],
		})
	})
	return out, err
}

func query(db *sqlite3.Conn, sql string, args []string, fn func(*sqlite3.Stmt)) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		st.BindText(i+1, a)
	}
	for st.Step() {
		fn(st)
	}
	return st.Err()
}

// platformSet changes what isn't empty. native is a day (YYYY-MM-DD), or
// "none" to take the day back.
func platformSet(db *sqlite3.Conn, capability, godeep, notes, native string) error {
	if native != "" && native != "none" {
		if _, err := time.Parse(time.DateOnly, native); err != nil {
			return fmt.Errorf("native must be YYYY-MM-DD or none, not %q", native)
		}
	}
	switch godeep {
	case "yes", "partial", "no", "":
	default:
		return fmt.Errorf("godeep must be yes, partial or no, not %q", godeep)
	}
	var n int
	err := query(db, `SELECT count(*) FROM platform_caps WHERE capability = ?`, []string{capability}, func(st *sqlite3.Stmt) {
		n = st.ColumnInt(0)
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("no platform capability %q (add it to platformSeed)", capability)
	}
	if godeep != "" {
		if err := execSQL(db, `UPDATE platform_caps SET godeep = ? WHERE capability = ?`, godeep, capability); err != nil {
			return err
		}
	}
	if notes != "" {
		if err := execSQL(db, `UPDATE platform_caps SET notes = ? WHERE capability = ?`, notes, capability); err != nil {
			return err
		}
	}
	switch native {
	case "":
	case "none":
		return execSQL(db, `DELETE FROM platform_seen WHERE capability = ?`, capability)
	default:
		return execSQL(db, `INSERT INTO platform_seen (capability, native) VALUES (?, ?)
			ON CONFLICT (capability) DO UPDATE SET native = excluded.native`, capability, native)
	}
	return nil
}

// platformCount is how far godeep is on some of the features that macOS and
// Linux both have.
type platformCount struct {
	Area                         string
	Seen, Unseen, Partial, Total int
}

// platformCounts counts by area, in the order of the names, and all together.
func platformCounts(rows []PlatformCap) (areas []platformCount, all platformCount) {
	all.Area = "all"
	at := map[string]int{}
	for _, r := range rows {
		if r.MacOS != "yes" || r.Linux != "yes" {
			continue
		}
		i, ok := at[r.Area]
		if !ok {
			i = len(areas)
			at[r.Area] = i
			areas = append(areas, platformCount{Area: r.Area})
		}
		for _, c := range []*platformCount{&areas[i], &all} {
			c.Total++
			switch {
			case r.GoDeep == "yes" && r.Native != "":
				c.Seen++
			case r.GoDeep == "yes":
				c.Unseen++
			case r.GoDeep == "partial":
				c.Partial++
			}
		}
	}
	slices.SortFunc(areas, func(a, b platformCount) int { return strings.Compare(a.Area, b.Area) })
	return areas, all
}

// bar draws the count 20 wide: seen on the Mac █, only in the code ▓,
// partial ▒, missing ░.
func (c platformCount) bar() string {
	const width = 20
	if c.Total == 0 {
		return ""
	}
	at := func(n int) int { return (n*width + c.Total/2) / c.Total }
	a, b, p := at(c.Seen), at(c.Seen+c.Unseen), at(c.Seen+c.Unseen+c.Partial)
	return strings.Repeat("█", a) + strings.Repeat("▓", b-a) + strings.Repeat("▒", p-b) + strings.Repeat("░", width-p)
}

func platformMarkdown(rows []PlatformCap) string {
	var b strings.Builder
	b.WriteString("\n## Platforms\n\n")
	b.WriteString("What macOS, a Linux desktop and Windows 11 provide, and whether godeep does. `yes`, `partial` or `no`. When the three are `yes`, godeep should be too. **On the Mac** is the day it was first seen working there; `yes` without a day is only in the code. Change a cell with `godev progress platform set CAPABILITY --godeep yes|partial|no --native YYYY-MM-DD`. The seed is `INSERT OR IGNORE`, so a set value stays.\n\n")
	areas, all := platformCounts(rows)
	b.WriteString("Features that macOS and Linux both have: █ seen working on the Mac, ▓ in the code but not seen there, ▒ partial, ░ missing.\n\n")
	b.WriteString("| Area | Progress | On the Mac | Only in the code | Partial | Missing | Features |\n|---|---|---|---|---|---|---|\n")
	for _, c := range append(areas, all) {
		fmt.Fprintf(&b, "| %s | `%s` | %d | %d | %d | %d | %d |\n", c.Area, c.bar(), c.Seen, c.Unseen, c.Partial, c.Total-c.Seen-c.Unseen-c.Partial, c.Total)
	}
	b.WriteString("\n| Area | Capability | macOS | Linux | Windows 11 | GoDeep | On the Mac | Notes |\n|---|---|---|---|---|---|---|---|\n")
	gaps := 0
	cell := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "|", `\|`)
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n",
			cell(r.Area), cell(r.Capability), r.MacOS, r.Linux, r.Win11, r.GoDeep, r.Native, cell(r.Notes))
		if r.MacOS == "yes" && r.Linux == "yes" && r.Win11 == "yes" && r.GoDeep != "yes" {
			gaps++
		}
	}
	fmt.Fprintf(&b, "\n%d of these are on macOS, Linux and Windows 11 and not yet `yes` in godeep.\n", gaps)
	return b.String()
}

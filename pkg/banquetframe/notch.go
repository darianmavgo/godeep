package banquetframe

// The notch. On a MacBook running Asahi with appledrm.show_notch=Y the
// panel scans out the rows beside the camera notch too (3456x2234 on the
// 16-inch, not 3456x2160), so a window tiled or made fullscreen at the
// top of the built-in screen puts its first rows beside, and partly
// under, the notch. The frame treats that band as special: the bar grows
// by SafeTop and keeps its controls below it, while its colour still
// runs to the window's edge.
//
// The band is the device tree's apple,notch-height (panel pixels) over
// the monitor's scale. A window's SafeTop is the part of the band its top
// edge is above, which needs the window's place on screen; Wayland
// doesn't tell a client that, so it comes from Hyprland's socket. On
// other compositors and machines SafeTop is 0. GODEEP_NOTCH_HEIGHT sets
// the band in logical pixels instead (0 turns it off).

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gioui.org/unit"
)

// SafeTop is how far down the frame of the Hyprland window with this pid
// (and, when the process has several windows, this title) must start to
// clear the notch. It is 0 when there is no notch or the window is below it.
func SafeTop(pid int, title string) unit.Dp {
	mons, wins, err := hyprState()
	if err != nil {
		return 0
	}
	return safeTopOf(notchPanelRows(), envBand(), mons, wins, pid, title)
}

// WatchSafeTop calls fn with SafeTop now and again whenever it changes,
// as Hyprland opens, closes, moves and re-tiles windows, until ctx ends.
// A window that is only resized (no Hyprland event) is caught the next
// time anything else happens; call SafeTop on a resize to be exact.
func WatchSafeTop(ctx context.Context, pid int, title string, fn func(unit.Dp)) {
	last := SafeTop(pid, title)
	fn(last)
	sock := hyprSocket(".socket2.sock")
	if sock == "" {
		return
	}
	go func() {
		for ctx.Err() == nil {
			c, err := net.Dial("unix", sock)
			if err != nil {
				select {
				case <-ctx.Done():
				case <-time.After(2 * time.Second):
				}
				continue
			}
			stop := context.AfterFunc(ctx, func() { c.Close() })
			sc := bufio.NewScanner(c)
			for sc.Scan() {
				if !geometryEvent(sc.Text()) {
					continue
				}
				if s := SafeTop(pid, title); s != last {
					last = s
					fn(s)
				}
			}
			stop()
			c.Close()
		}
	}()
}

// geometryEvent: a Hyprland event after which a window may have moved.
func geometryEvent(line string) bool {
	name, _, _ := strings.Cut(line, ">>")
	switch strings.TrimSuffix(name, "v2") {
	case "openwindow", "closewindow", "movewindow", "changefloatingmode", "fullscreen",
		"workspace", "activewindow", "monitoradded", "monitorremoved", "configreloaded":
		return true
	}
	return false
}

type hyprMonitor struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Y      int     `json:"y"`
	Scale  float64 `json:"scale"`
	Height int     `json:"height"`
}

type hyprClient struct {
	At      [2]int `json:"at"`
	Monitor int    `json:"monitor"`
	Pid     int    `json:"pid"`
	Title   string `json:"title"`
	Mapped  bool   `json:"mapped"`
}

// safeTopOf: rows is the notch in panel pixels (0: none), band a logical
// override (<0: none).
func safeTopOf(rows int, band float64, mons []hyprMonitor, wins []hyprClient, pid int, title string) unit.Dp {
	var w *hyprClient
	for i := range wins {
		c := &wins[i]
		if c.Pid != pid || !c.Mapped {
			continue
		}
		if w == nil || c.Title == title {
			w = c
		}
	}
	if w == nil {
		return 0
	}
	for _, m := range mons {
		if m.ID != w.Monitor || !builtIn(m.Name) {
			continue
		}
		b := band
		if b < 0 {
			if rows <= 0 || m.Scale <= 0 {
				return 0
			}
			b = float64(rows) / m.Scale
		}
		return unit.Dp(max(0, b-float64(w.At[1]-m.Y)))
	}
	return 0
}

// builtIn: the laptop's own panel, the one with the notch.
func builtIn(name string) bool {
	return strings.HasPrefix(name, "eDP") || strings.HasPrefix(name, "LVDS") || strings.HasPrefix(name, "DSI")
}

func envBand() float64 {
	if v, ok := os.LookupEnv("GODEEP_NOTCH_HEIGHT"); ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			return f
		}
	}
	return -1
}

// notchPanelRows: the notch's height in panel pixels when appledrm shows
// the rows beside it, else 0.
func notchPanelRows() int {
	if !paramOn("show_notch") && !paramOn("t6030_show_notch") {
		return 0
	}
	paths, _ := filepath.Glob("/proc/device-tree/soc/dcp@*/apple,notch-height")
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil && len(b) == 4 {
			if n := int(binary.BigEndian.Uint32(b)); n > 0 {
				return n
			}
		}
	}
	return 0
}

func paramOn(name string) bool {
	b, err := os.ReadFile("/sys/module/appledrm/parameters/" + name)
	return err == nil && strings.TrimSpace(string(b)) == "Y"
}

func hyprSocket(name string) string {
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if sig == "" {
		return ""
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return filepath.Join(dir, "hypr", sig, name)
}

func hyprState() ([]hyprMonitor, []hyprClient, error) {
	var mons []hyprMonitor
	var wins []hyprClient
	if err := hyprQuery("j/monitors", &mons); err != nil {
		return nil, nil, err
	}
	if err := hyprQuery("j/clients", &wins); err != nil {
		return nil, nil, err
	}
	return mons, wins, nil
}

func hyprQuery(cmd string, v any) error {
	sock := hyprSocket(".socket.sock")
	if sock == "" {
		return os.ErrNotExist
	}
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(c, cmd); err != nil {
		return err
	}
	b, err := io.ReadAll(c)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

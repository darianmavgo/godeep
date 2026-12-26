// Package menu parses GoBoot multi-OS boot menus (goboot.conf and Boot Loader
// Specification /loader/entries/*.conf) and drives the pure interactive menu
// state machine (no hardware dependencies).
package menu

import (
	"fmt"
	"strings"
)

// Entry is one bootable OS/kernel entry (GoDeep, Omarchy Linux, or any ARM64
// Linux/BLS kernel on a FAT32 or ext2/3/4 partition).
type Entry struct {
	ID     string // short identifier ("godeep", "omarchy", "macos", ...)
	Title  string // human-readable menu label
	Part   string // GPT PARTUUID (preferred) or GPT partition name / FS label
	Kernel string // path on Part (raw ARM64 Image, Image.gz, or EFI zboot)
	Initrd string // optional initramfs path on Part ("" or "-" for none)
	DTB    string // optional DTB path on Part ("" or "-" for GoBoot's built-in DTB)
	Args   string // kernel command line (/chosen/bootargs)
	Action string // optional built-in action (e.g. "macos" to set NVRAM alt-boot-volume and reboot into macOS)
}

// Config is a parsed goboot.conf file.
type Config struct {
	Timeout int     // auto-boot countdown in seconds (0 = boot default immediately unless key held)
	Default string  // default Entry.ID (empty = first entry)
	Entries []Entry
}

// DefaultIndex returns the index of the default entry (or 0 if not found).
func (c *Config) DefaultIndex() int {
	for i, e := range c.Entries {
		if e.ID != "" && e.ID == c.Default {
			return i
		}
	}
	return 0
}

// Parse parses a goboot.conf file.
//
// Format:
//
//	timeout=3
//	default=godeep
//
//	[entry]
//	id=godeep
//	title=GoDeep OS (latest)
//	part=<PARTUUID>
//	kernel=godeep/latest/Image.gz
//	dtb=-
//	args=
func Parse(data []byte) (*Config, error) {
	cfg := &Config{Timeout: 3}
	var cur *Entry
	flush := func() error {
		if cur == nil {
			return nil
		}
		if cur.Action == "" {
			if cur.Kernel == "" {
				return fmt.Errorf("menu: entry %q missing kernel", cur.ID)
			}
			if cur.Part == "" {
				return fmt.Errorf("menu: entry %q missing part", cur.ID)
			}
		}
		if cur.Title == "" {
			cur.Title = cur.ID
			if cur.Title == "" {
				cur.Title = cur.Kernel
			}
		}
		if cur.DTB == "-" {
			cur.DTB = ""
		}
		if cur.Initrd == "-" {
			cur.Initrd = ""
		}
		cfg.Entries = append(cfg.Entries, *cur)
		cur = nil
		return nil
	}

	for lineNo, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if line == "[entry]" {
			if err := flush(); err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNo+1, err)
			}
			cur = &Entry{}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("menu: line %d: expected key=value, got %q", lineNo+1, line)
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if cur == nil {
			switch k {
			case "timeout":
				n := 0
				if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n < 0 {
					return nil, fmt.Errorf("menu: line %d: bad timeout %q", lineNo+1, v)
				}
				cfg.Timeout = n
			case "default":
				cfg.Default = v
			}
			continue
		}
		switch k {
		case "id":
			cur.ID = v
		case "title":
			cur.Title = v
		case "part", "partuuid":
			cur.Part = v
		case "kernel", "linux":
			cur.Kernel = strings.TrimPrefix(v, "/")
		case "initrd":
			cur.Initrd = strings.TrimPrefix(v, "/")
		case "dtb", "devicetree":
			cur.DTB = strings.TrimPrefix(v, "/")
		case "args", "options":
			if cur.Args == "" {
				cur.Args = v
			} else if v != "" {
				cur.Args += " " + v
			}
		case "action":
			cur.Action = v
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ParseBLS parses a freedesktop Boot Loader Specification entry file
// (/loader/entries/*.conf) located on partition partUUID.
func ParseBLS(partUUID, id string, data []byte) (Entry, error) {
	e := Entry{ID: id, Part: partUUID}
	var version string
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := cutWhitespace(line)
		if !ok {
			continue
		}
		switch strings.ToLower(k) {
		case "title":
			e.Title = v
		case "version":
			version = v
		case "linux":
			e.Kernel = strings.TrimPrefix(v, "/")
		case "initrd":
			e.Initrd = strings.TrimPrefix(v, "/")
		case "devicetree":
			e.DTB = strings.TrimPrefix(v, "/")
		case "options":
			if e.Args == "" {
				e.Args = v
			} else if v != "" {
				e.Args += " " + v
			}
		}
	}
	if e.Kernel == "" {
		return Entry{}, fmt.Errorf("bls %q: missing linux directive", id)
	}
	if e.Title == "" {
		e.Title = id
	}
	if version != "" && !strings.Contains(e.Title, version) {
		e.Title += " (" + version + ")"
	}
	return e, nil
}

func cutWhitespace(s string) (key, val string, ok bool) {
	i := strings.IndexAny(s, " \t")
	if i <= 0 {
		return "", "", false
	}
	return s[:i], strings.TrimSpace(s[i+1:]), true
}

// Format serializes cfg back into goboot.conf format.
func (c *Config) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# GoBoot boot menu (GODEEPDATA:/goboot/goboot.conf)\n")
	fmt.Fprintf(&b, "timeout=%d\n", c.Timeout)
	if c.Default != "" {
		fmt.Fprintf(&b, "default=%s\n", c.Default)
	}
	for _, e := range c.Entries {
		b.WriteString("\n[entry]\n")
		if e.ID != "" {
			fmt.Fprintf(&b, "id=%s\n", e.ID)
		}
		if e.Title != "" {
			fmt.Fprintf(&b, "title=%s\n", e.Title)
		}
		fmt.Fprintf(&b, "part=%s\n", e.Part)
		fmt.Fprintf(&b, "kernel=%s\n", e.Kernel)
		if e.Initrd != "" {
			fmt.Fprintf(&b, "initrd=%s\n", e.Initrd)
		}
		if e.DTB != "" {
			fmt.Fprintf(&b, "dtb=%s\n", e.DTB)
		} else {
			b.WriteString("dtb=-\n")
		}
		if e.Args != "" {
			fmt.Fprintf(&b, "args=%s\n", e.Args)
		}
	}
	return b.String()
}

// Key is an abstract boot-menu navigation key.
type Key int

const (
	KeyNone Key = iota
	KeyUp
	KeyDown
	KeyEnter
	KeySpace
	KeyEsc
	KeyDigit1
	KeyDigit2
	KeyDigit3
	KeyDigit4
	KeyDigit5
	KeyDigit6
	KeyDigit7
	KeyDigit8
	KeyDigit9
)

// State tracks interactive selection and auto-boot countdown.
type State struct {
	Entries       []Entry
	Selected      int
	RemainingSec  int
	TimerStopped  bool
	Confirmed     bool
}

// NewState creates a menu state starting at cfg.DefaultIndex().
func NewState(cfg *Config) *State {
	sel := cfg.DefaultIndex()
	if sel < 0 || sel >= len(cfg.Entries) {
		sel = 0
	}
	return &State{
		Entries:      cfg.Entries,
		Selected:     sel,
		RemainingSec: cfg.Timeout,
	}
}

// HandleKey applies one keypress to the menu state. Returns true if the display
// should redraw.
func (s *State) HandleKey(k Key) bool {
	if len(s.Entries) == 0 || s.Confirmed || k == KeyNone {
		return false
	}
	switch k {
	case KeyUp:
		s.TimerStopped = true
		s.Selected = (s.Selected + len(s.Entries) - 1) % len(s.Entries)
		return true
	case KeyDown:
		s.TimerStopped = true
		s.Selected = (s.Selected + 1) % len(s.Entries)
		return true
	case KeySpace, KeyEsc:
		if !s.TimerStopped {
			s.TimerStopped = true
			return true
		}
		return false
	case KeyEnter:
		s.Confirmed = true
		return true
	default:
		if k >= KeyDigit1 && k <= KeyDigit9 {
			idx := int(k - KeyDigit1)
			if idx < len(s.Entries) {
				s.Selected = idx
				s.TimerStopped = true
				s.Confirmed = true
				return true
			}
		}
	}
	return false
}

// Tick advances the countdown by one second. When it hits zero, Confirmed
// becomes true and the currently selected entry boots.
func (s *State) Tick() bool {
	if s.TimerStopped || s.Confirmed || len(s.Entries) == 0 {
		return false
	}
	if s.RemainingSec <= 1 {
		s.RemainingSec = 0
		s.Confirmed = true
		return true
	}
	s.RemainingSec--
	return true
}

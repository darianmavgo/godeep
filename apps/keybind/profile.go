// Package keybind stores and applies keybinding profiles in godeep.db
// (settings namespaces keybind.profiles and keybind.active) for both GoDeep's
// own desktop compositor and supported host desktops (Omarchy / Hyprland Lua).
package keybind

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"godeep/kernel/input"
)

// ActiveKey is the key in settings.KeybindActive storing the active profile.
const ActiveKey = "current"

// DefaultProfile is used when no profile has been chosen yet.
const DefaultProfile = "godeep"

// Target selects where a profile is applied.
const (
	TargetAuto   = ""
	TargetBoth   = "both"
	TargetHost   = "host"
	TargetGoDeep = "godeep"
)

// Profile is a named collection of keybinding rules and explicit unbinds stored
// as JSON in godeep.db (keybind.profiles).
type Profile struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Unbinds     []string `json:"unbinds,omitempty"`
	Bindings    []Rule   `json:"bindings"`
}

// Rule maps one normalized key combo to either a synthesized app shortcut
// (Send) or a window-manager action (Action), optionally scoped by When with
// an optional FallbackAction / FallbackSend when When does not match.
type Rule struct {
	Combo          string `json:"combo"`
	Description    string `json:"description,omitempty"`
	When           string `json:"when,omitempty"`
	Send           string `json:"send,omitempty"`
	Action         string `json:"action,omitempty"`
	FallbackAction string `json:"fallback_action,omitempty"`
	FallbackSend   string `json:"fallback_send,omitempty"`
}

// Active records which profile is selected in godeep.db (keybind.active).
type Active struct {
	Profile string `json:"profile"`
	Target  string `json:"target,omitempty"`
}

// WindowContext describes the currently focused window for scoped rules.
type WindowContext struct {
	IsBrowser  bool
	IsTerminal bool
	Class      string
	Title      string
}

// Chord is a parsed key combination in both canonical text and USB HID form.
type Chord struct {
	Super bool
	Ctrl  bool
	Alt   bool
	Shift bool
	Key   string // canonical key token (e.g. "W", "1", "RETURN", "BRACKETLEFT")
	Code  uint16 // USB HID usage code (0 when unknown)
}

// String returns the canonical combo string, e.g. "SUPER + SHIFT + T".
func (c Chord) String() string {
	var parts []string
	if c.Super {
		parts = append(parts, "SUPER")
	}
	if c.Ctrl {
		parts = append(parts, "CTRL")
	}
	if c.Alt {
		parts = append(parts, "ALT")
	}
	if c.Shift {
		parts = append(parts, "SHIFT")
	}
	if c.Key != "" {
		parts = append(parts, c.Key)
	}
	return strings.Join(parts, " + ")
}

// HyprMods returns the modifier string for Hyprland's send_key_state, e.g. "CTRL + SHIFT".
func (c Chord) HyprMods() string {
	var parts []string
	if c.Super {
		parts = append(parts, "SUPER")
	}
	if c.Ctrl {
		parts = append(parts, "CTRL")
	}
	if c.Alt {
		parts = append(parts, "ALT")
	}
	if c.Shift {
		parts = append(parts, "SHIFT")
	}
	return strings.Join(parts, " + ")
}

// HyprKeySym returns the XKB keysym name for Hyprland send_key_state.
func (c Chord) HyprKeySym() string {
	if s, ok := keyToXKB[c.Key]; ok {
		return s
	}
	return c.Key
}

// HyprBindKey returns the Hyprland bind key token; Omarchy binds digits and
// minus/equal by XKB keycode (code:10..code:21), so using the same keycode
// ensures o.rebind / hl.unbind cleanly replaces Omarchy's defaults.
func (c Chord) HyprBindKey() (bindKey string, keycode string) {
	if kc, ok := omarchyKeycodes[c.Key]; ok {
		return kc, kc
	}
	return c.Key, ""
}

// HyprBindCombo returns the combo string suitable for hl.unbind / o.rebind.
func (c Chord) HyprBindCombo() string {
	bk, _ := c.HyprBindKey()
	mods := c.HyprMods()
	if mods == "" {
		return bk
	}
	return mods + " + " + bk
}

// MatchesEvent reports whether a GoDeep input.Event matches this chord.
func (c Chord) MatchesEvent(e input.Event) bool {
	if c.Code == 0 || e.Code != c.Code {
		return false
	}
	super := e.Mods&(input.ModLGUI|input.ModRGUI) != 0
	ctrl := e.Mods&(input.ModLCtrl|input.ModRCtrl) != 0
	alt := e.Mods&(input.ModLAlt|input.ModRAlt) != 0
	shift := e.Mods&(input.ModLShift|input.ModRShift) != 0
	return super == c.Super && ctrl == c.Ctrl && alt == c.Alt && shift == c.Shift
}

// ToEvent converts this chord to an input.Event with the given kind.
func (c Chord) ToEvent(kind input.Kind) input.Event {
	var mods byte
	if c.Super {
		mods |= input.ModLGUI
	}
	if c.Ctrl {
		mods |= input.ModLCtrl
	}
	if c.Alt {
		mods |= input.ModLAlt
	}
	if c.Shift {
		mods |= input.ModLShift
	}
	return input.Event{Kind: kind, Code: c.Code, Mods: mods}
}

// Match is the result of resolving a key event against a Profile.
type Match struct {
	Rule      Rule
	Action    string
	Send      string
	SendChord Chord
	HasSend   bool
}

// NormalizeName validates and lowercases a profile name.
func NormalizeName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return "", fmt.Errorf("keybind: empty profile name")
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return "", fmt.Errorf("keybind: invalid profile name %q (use letters, digits, '-' or '_')", name)
	}
	return name, nil
}

// NormalizeTarget validates a target flag ("", "both", "host", "godeep").
func NormalizeTarget(t string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "auto":
		return TargetAuto, nil
	case "both", "all":
		return TargetBoth, nil
	case "host", "os", "omarchy", "hyprland":
		return TargetHost, nil
	case "godeep", "internal", "desktop":
		return TargetGoDeep, nil
	default:
		return "", fmt.Errorf("keybind: unknown target %q (want host, godeep, or both)", t)
	}
}

// ParseCombo parses shortcut strings like "SUPER + SHIFT + T", "Cmd+W", or "Ctrl+1".
func ParseCombo(s string) (Chord, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return Chord{}, fmt.Errorf("keybind: empty combo")
	}
	// Split on '+' while preserving literal '+' if someone writes "SUPER + +"
	tokens := splitCombo(raw)
	if len(tokens) == 0 {
		return Chord{}, fmt.Errorf("keybind: empty combo %q", s)
	}
	var c Chord
	for _, tok := range tokens {
		up := strings.ToUpper(strings.TrimSpace(tok))
		if up == "" {
			continue
		}
		switch up {
		case "SUPER", "CMD", "COMMAND", "META", "WIN", "MOD4", "GUI", "LOGO":
			c.Super = true
		case "CTRL", "CONTROL":
			c.Ctrl = true
		case "ALT", "OPT", "OPTION", "MOD1":
			c.Alt = true
		case "SHIFT":
			c.Shift = true
		default:
			if c.Key != "" {
				return Chord{}, fmt.Errorf("keybind: multiple keys in combo %q (%q and %q)", s, c.Key, up)
			}
			canon, code, err := parseKeyToken(up)
			if err != nil {
				return Chord{}, fmt.Errorf("keybind: combo %q: %w", s, err)
			}
			c.Key = canon
			c.Code = code
		}
	}
	if c.Key == "" {
		return Chord{}, fmt.Errorf("keybind: combo %q has no key", s)
	}
	return c, nil
}

// NormalizeCombo parses s and returns its canonical string form.
func NormalizeCombo(s string) (string, error) {
	c, err := ParseCombo(s)
	if err != nil {
		return "", err
	}
	return c.String(), nil
}

func splitCombo(s string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '+' {
			t := strings.TrimSpace(cur.String())
			if t != "" {
				out = append(out, t)
				cur.Reset()
			} else if i == len(s)-1 || strings.TrimSpace(s[i+1:]) == "" {
				// Trailing literal '+' as key (e.g. "Super++")
				out = append(out, "EQUAL")
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if t := strings.TrimSpace(cur.String()); t != "" {
		out = append(out, t)
	}
	return out
}

func parseKeyToken(up string) (string, uint16, error) {
	if alias, ok := keyAliases[up]; ok {
		up = alias
	}
	if code, ok := keyToHID[up]; ok {
		return up, code, nil
	}
	// Accept raw Hyprland code:<N> tokens for host-only unbinds/binds.
	if strings.HasPrefix(up, "CODE:") {
		if _, err := strconv.Atoi(strings.TrimPrefix(up, "CODE:")); err == nil {
			return "code:" + strings.TrimPrefix(up, "CODE:"), 0, nil
		}
	}
	return "", 0, fmt.Errorf("unknown key %q", up)
}

// Validate normalizes and checks all fields of a Profile.
func (p *Profile) Validate() error {
	name, err := NormalizeName(p.Name)
	if err != nil {
		return err
	}
	p.Name = name
	var unbinds []string
	for _, u := range p.Unbinds {
		nu, err := NormalizeCombo(u)
		if err != nil {
			return fmt.Errorf("unbind %q: %w", u, err)
		}
		if !slices.Contains(unbinds, nu) {
			unbinds = append(unbinds, nu)
		}
	}
	p.Unbinds = unbinds
	for i := range p.Bindings {
		if err := p.Bindings[i].Validate(); err != nil {
			return fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	return nil
}

// Validate normalizes and checks a single Rule.
func (r *Rule) Validate() error {
	combo, err := NormalizeCombo(r.Combo)
	if err != nil {
		return err
	}
	r.Combo = combo
	r.When = strings.TrimSpace(r.When)
	if r.When != "" {
		low := strings.ToLower(r.When)
		if low != "browser" && low != "terminal" && low != "not-terminal" && !strings.HasPrefix(low, "class:") {
			return fmt.Errorf("unknown when scope %q (want browser, terminal, not-terminal, or class:<name>)", r.When)
		}
		if strings.HasPrefix(low, "class:") {
			r.When = "class:" + strings.TrimSpace(r.When[len("class:"):])
			if r.When == "class:" {
				return fmt.Errorf("empty class: scope")
			}
		} else {
			r.When = low
		}
	}
	if strings.TrimSpace(r.Send) != "" {
		ns, err := NormalizeCombo(r.Send)
		if err != nil {
			return fmt.Errorf("send %q: %w", r.Send, err)
		}
		r.Send = ns
	}
	if strings.TrimSpace(r.FallbackSend) != "" {
		ns, err := NormalizeCombo(r.FallbackSend)
		if err != nil {
			return fmt.Errorf("fallback_send %q: %w", r.FallbackSend, err)
		}
		r.FallbackSend = ns
	}
	r.Action = strings.ToLower(strings.TrimSpace(r.Action))
	r.FallbackAction = strings.ToLower(strings.TrimSpace(r.FallbackAction))
	if r.Send == "" && r.Action == "" {
		return fmt.Errorf("rule for %s needs either send or action", r.Combo)
	}
	return nil
}

// SetRule replaces an existing rule with the same Combo or appends it.
func (p *Profile) SetRule(r Rule) error {
	if err := r.Validate(); err != nil {
		return err
	}
	for i := range p.Bindings {
		if p.Bindings[i].Combo == r.Combo {
			p.Bindings[i] = r
			return nil
		}
	}
	p.Bindings = append(p.Bindings, r)
	return nil
}

// RemoveRule deletes any rule matching combo (and returns whether one was found).
func (p *Profile) RemoveRule(combo string) (bool, error) {
	nc, err := NormalizeCombo(combo)
	if err != nil {
		return false, err
	}
	for i := range p.Bindings {
		if p.Bindings[i].Combo == nc {
			p.Bindings = append(p.Bindings[:i], p.Bindings[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

// AddUnbind adds combo to the profile's unbind list (deduplicated).
func (p *Profile) AddUnbind(combo string) (string, error) {
	nc, err := NormalizeCombo(combo)
	if err != nil {
		return "", err
	}
	if !slices.Contains(p.Unbinds, nc) {
		p.Unbinds = append(p.Unbinds, nc)
	}
	return nc, nil
}

// MatchesScope reports whether wctx satisfies a rule's When filter.
func MatchesScope(when string, wctx WindowContext) bool {
	switch strings.ToLower(strings.TrimSpace(when)) {
	case "":
		return true
	case "browser":
		return wctx.IsBrowser
	case "terminal":
		return wctx.IsTerminal
	case "not-terminal":
		return !wctx.IsTerminal
	default:
		if sub, ok := strings.CutPrefix(strings.ToLower(when), "class:"); ok {
			sub = strings.TrimSpace(sub)
			if sub == "" {
				return false
			}
			return strings.Contains(strings.ToLower(wctx.Class), sub) ||
				strings.Contains(strings.ToLower(wctx.Title), sub)
		}
		return false
	}
}

// Lookup resolves a GoDeep input.Event against the profile's rules for wctx.
func (p Profile) Lookup(e input.Event, wctx WindowContext) (Match, bool) {
	for _, r := range p.Bindings {
		ch, err := ParseCombo(r.Combo)
		if err != nil || !ch.MatchesEvent(e) {
			continue
		}
		if MatchesScope(r.When, wctx) {
			return buildMatch(r, r.Action, r.Send), true
		}
		if r.FallbackAction != "" || r.FallbackSend != "" {
			return buildMatch(r, r.FallbackAction, r.FallbackSend), true
		}
		// Rule matched the key, scoped to another app, with no fallback:
		// do not swallow the event (or treat as none).
		return Match{Rule: r, Action: "none"}, true
	}
	return Match{}, false
}

func buildMatch(r Rule, action, send string) Match {
	m := Match{Rule: r, Action: action, Send: send}
	if send != "" {
		if sc, err := ParseCombo(send); err == nil {
			m.SendChord = sc
			m.HasSend = true
		}
	}
	return m
}

// CheatSheetLines formats the profile for GoDeep's Super+K overlay.
func (p Profile) CheatSheetLines() []string {
	lines := []string{
		fmt.Sprintf("Profile: %s — %s", p.Name, p.Description),
		"Switch profiles: keybind <macos|omarchy|godeep>  (keybind ls)",
		"",
	}
	for _, r := range p.Bindings {
		desc := r.Description
		if desc == "" {
			if r.Send != "" {
				desc = "Send " + r.Send
			} else {
				desc = r.Action
			}
		}
		scope := ""
		if r.When != "" {
			scope = " [" + r.When + "]"
		}
		lines = append(lines, fmt.Sprintf("  %-22s %s%s", r.Combo, desc, scope))
	}
	if len(p.Unbinds) > 0 {
		lines = append(lines, "", "Disabled host bindings: "+strings.Join(p.Unbinds, ", "))
	}
	return lines
}

var keyAliases = map[string]string{
	"ENTER":      "RETURN",
	"RET":        "RETURN",
	"ESC":        "ESCAPE",
	"BS":         "BACKSPACE",
	"DEL":        "DELETE",
	"SPC":        "SPACE",
	"[":          "BRACKETLEFT",
	"]":          "BRACKETRIGHT",
	"=":          "EQUAL",
	"PLUS":       "EQUAL",
	"-":          "MINUS",
	"`":          "GRAVE",
	"~":          "GRAVE",
	",":          "COMMA",
	".":          "PERIOD",
	"/":          "SLASH",
	";":          "SEMICOLON",
	"'":          "APOSTROPHE",
	"\\":         "BACKSLASH",
	"PGUP":       "PAGEUP",
	"PGDN":       "PAGEDOWN",
	"PAGE_UP":    "PAGEUP",
	"PAGE_DOWN":  "PAGEDOWN",
	"LEFTARROW":  "LEFT",
	"RIGHTARROW": "RIGHT",
	"UPARROW":    "UP",
	"DOWNARROW":  "DOWN",
}

// keyToHID maps canonical key names to USB HID keyboard usage IDs (Usage Page 0x07).
var keyToHID = map[string]uint16{
	"A": 0x04, "B": 0x05, "C": 0x06, "D": 0x07, "E": 0x08, "F": 0x09,
	"G": 0x0a, "H": 0x0b, "I": 0x0c, "J": 0x0d, "K": 0x0e, "L": 0x0f,
	"M": 0x10, "N": 0x11, "O": 0x12, "P": 0x13, "Q": 0x14, "R": 0x15,
	"S": 0x16, "T": 0x17, "U": 0x18, "V": 0x19, "W": 0x1a, "X": 0x1b,
	"Y": 0x1c, "Z": 0x1d,
	"1": 0x1e, "2": 0x1f, "3": 0x20, "4": 0x21, "5": 0x22,
	"6": 0x23, "7": 0x24, "8": 0x25, "9": 0x26, "0": 0x27,
	"RETURN": 0x28, "ESCAPE": 0x29, "BACKSPACE": 0x2a, "TAB": 0x2b, "SPACE": 0x2c,
	"MINUS": 0x2d, "EQUAL": 0x2e, "BRACKETLEFT": 0x2f, "BRACKETRIGHT": 0x30,
	"BACKSLASH": 0x31, "SEMICOLON": 0x33, "APOSTROPHE": 0x34, "GRAVE": 0x35,
	"COMMA": 0x36, "PERIOD": 0x37, "SLASH": 0x38,
	"F1": 0x3a, "F2": 0x3b, "F3": 0x3c, "F4": 0x3d, "F5": 0x3e, "F6": 0x3f,
	"F7": 0x40, "F8": 0x41, "F9": 0x42, "F10": 0x43, "F11": 0x44, "F12": 0x45,
	"HOME": 0x4a, "PAGEUP": 0x4b, "DELETE": 0x4c, "END": 0x4d, "PAGEDOWN": 0x4e,
	"RIGHT": 0x4f, "LEFT": 0x50, "DOWN": 0x51, "UP": 0x52,
}

// keyToXKB maps canonical key names to XKB keysym names for Hyprland send_key_state.
var keyToXKB = map[string]string{
	"RETURN":       "Return",
	"ESCAPE":       "Escape",
	"BACKSPACE":    "BackSpace",
	"TAB":          "Tab",
	"SPACE":        "space",
	"MINUS":        "minus",
	"EQUAL":        "equal",
	"BRACKETLEFT":  "bracketleft",
	"BRACKETRIGHT": "bracketright",
	"BACKSLASH":    "backslash",
	"SEMICOLON":    "semicolon",
	"APOSTROPHE":   "apostrophe",
	"GRAVE":        "grave",
	"COMMA":        "comma",
	"PERIOD":       "period",
	"SLASH":        "slash",
	"HOME":         "Home",
	"PAGEUP":       "Page_Up",
	"DELETE":       "Delete",
	"END":          "End",
	"PAGEDOWN":     "Page_Down",
	"RIGHT":        "Right",
	"LEFT":         "Left",
	"DOWN":         "Down",
	"UP":           "Up",
}

// omarchyKeycodes matches how Omarchy binds number row and minus/equal in Hyprland.
var omarchyKeycodes = map[string]string{
	"1":     "code:10",
	"2":     "code:11",
	"3":     "code:12",
	"4":     "code:13",
	"5":     "code:14",
	"6":     "code:15",
	"7":     "code:16",
	"8":     "code:17",
	"9":     "code:18",
	"0":     "code:19",
	"MINUS": "code:20",
	"EQUAL": "code:21",
}

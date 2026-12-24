// Package mode is the table of the browser's default values: Chromium's, with
// the file of its source that each is from, and those of other modes, which
// say only what they have otherwise. The browser reads its values from the
// mode it is in (Mode.Get), so that two modes are compared by comparing rows
// (Compare), and a new mode is a few lines in modes.txt or rows in godeep.db
// (browser_settings, settings.BrowserModes).
//
// One thing is the same in every mode, and no row changes it: scripts are told
// when a program drives the browser. No row is for a single site.
package mode

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/bits"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Default is the mode that Gomium is to come to, which others say their
// differences from, and the one of a fetch.Fetcher that was given none.
const Default = "chromium162"

// Today is the mode of what Gomium does now, of all that Default asks for, and
// the one that it starts in if none is named.
const Today = "gomium162"

// Renamed is what the mode called name is called now: "chromium" was the first
// name of chromium162, and choices and rows in godeep.db may still have it.
func Renamed(name string) string {
	if name == "chromium" {
		return "chromium162"
	}
	return name
}

//go:embed modes.txt
var builtin string

//go:embed gomium162.txt
var gomium162 string

// Info is a mode's own row.
type Info struct{ Name, Parent, About string }

// Key is one value's row: what is known of it apart from the modes.
type Key struct{ Name, Used, Source, Chromium, Note string }

// Fixed says that no mode can change it.
func (k Key) Fixed() bool { return k.Used == "fixed" }

// Table is all modes and their values.
type Table struct {
	Modes  []Info
	Keys   []Key
	Areas  []Area
	Values map[string]map[string]string // by mode, then by key, with its @platform
	Notes  map[string]map[string]string // the same, where a mode says more than the key
}

var platforms = []string{"windows", "macos", "linux"}

// Builtin is the table that Gomium comes with. It is shared: Clone it first
// to change it.
var Builtin = sync.OnceValue(func() *Table {
	t, err := Parse(Text())
	if err != nil {
		panic("mode: modes.txt: " + err.Error()) // a test reads it
	}
	return t
})

// Text is what Builtin is from: modes.txt, and gomium162.txt as another mode.
func Text() string {
	return builtin + "\nmode\t" + Today + "\t" + Default + "\tWhat Gomium really does today, as chromium162: that has the values it is to come to\n" + gomium162
}

// Parse reads a table in the form of modes.txt.
func Parse(text string) (*Table, error) {
	t := &Table{Values: map[string]map[string]string{}, Notes: map[string]map[string]string{}}
	at := ""
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		var err error
		switch {
		case f[0] == "mode" && len(f) == 4:
			at = f[1]
			err = t.AddMode(Info{f[1], strings.TrimPrefix(f[2], "-"), f[3]})
		case f[0] == "area" && len(f) == 3:
			t.Areas = append(t.Areas, Area{f[1], f[2]})
		case f[0] == "key" && len(f) == 6:
			if _, ok := t.Key(f[1]); ok {
				err = errors.New("the key is there already")
			}
			if f[4] == "-" {
				f[4], _ = strings.CutPrefix(f[1], "preference.")
				if f[4] == f[1] {
					f[4] = ""
				}
			}
			t.Keys = append(t.Keys, Key{f[1], f[2], f[3], f[4], f[5]})
		case (len(f) == 2 || len(f) == 3) && at != "":
			if _, ok := t.Values[at][f[0]]; ok {
				err = errors.New("the value is there already")
			} else if f[1] == "=" && len(f) == 2 {
				err = errors.New("= needs a note: without one the line says nothing")
			} else if len(f) == 3 {
				if t.Notes[at] == nil {
					t.Notes[at] = map[string]string{}
				}
				name, _, _ := strings.Cut(f[0], "@")       // one note for all platforms
				if t.Notes[at][name] = f[2]; f[1] == "=" { // its parent's
					continue
				}
				err = t.set(at, f[0], f[1], true)
			} else {
				err = t.set(at, f[0], f[1], true)
			}
		default:
			err = errors.New("not a line of a table")
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
	}
	return t, nil
}

// Clone is a copy to change.
func (t *Table) Clone() *Table {
	c := &Table{Modes: slices.Clone(t.Modes), Keys: slices.Clone(t.Keys), Values: map[string]map[string]string{}, Notes: t.Notes}
	for m, v := range t.Values {
		c.Values[m] = maps.Clone(v)
	}
	return c
}

// Key is the row of the key of this name, without @platform.
func (t *Table) Key(name string) (Key, bool) {
	i := slices.IndexFunc(t.Keys, func(k Key) bool { return k.Name == name })
	if i < 0 {
		return Key{}, false
	}
	return t.Keys[i], true
}

func (t *Table) mode(name string) (Info, bool) {
	i := slices.IndexFunc(t.Modes, func(m Info) bool { return m.Name == name })
	if i < 0 {
		return Info{}, false
	}
	return t.Modes[i], true
}

// AddMode adds a mode, whose parent has to be there already.
func (t *Table) AddMode(m Info) error {
	if m.Name == "" || strings.ContainsAny(m.Name, " \t,@") {
		return fmt.Errorf("mode %q: not a name", m.Name)
	}
	if _, ok := t.mode(m.Name); ok {
		return fmt.Errorf("mode %s: there already", m.Name)
	}
	if _, ok := t.mode(m.Parent); !ok && (m.Parent != "" || len(t.Modes) > 0) {
		return fmt.Errorf("mode %s: no parent %q", m.Name, m.Parent)
	}
	t.Modes = append(t.Modes, m)
	t.Values[m.Name] = map[string]string{}
	return nil
}

// Set gives key, which can end in @platform, another value in a mode.
func (t *Table) Set(mode, key, value string) error { return t.set(mode, key, value, false) }

func (t *Table) set(mode, key, value string, first bool) error {
	name, platform, on := strings.Cut(key, "@")
	k, ok := t.Key(name)
	switch {
	case t.Values[mode] == nil:
		return fmt.Errorf("no mode %q", mode)
	case !ok:
		return fmt.Errorf("no key %q", name)
	case on && !slices.Contains(platforms, platform):
		return fmt.Errorf("%s: no platform %q", name, platform)
	case k.Fixed() && !(first && mode == Default):
		return fmt.Errorf("%s is the same in every mode", name)
	}
	t.Values[mode][key] = value
	return nil
}

// Platform is the one that Gomium says it is on. Godeep's own is the Mac it
// runs on.
func Platform() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "linux":
		return "linux"
	}
	return "macos"
}

// Mode is one mode of a table on one platform. It doesn't change.
type Mode struct {
	Info
	values map[string]string
	memory uint64 // of the computer, 0: not known
}

// Mode is the mode of that name with all its values, its parents' too.
func (t *Table) Mode(name, platform string) (*Mode, error) {
	info, ok := t.mode(name)
	if !ok {
		var names []string
		for _, m := range t.Modes {
			names = append(names, m.Name)
		}
		return nil, fmt.Errorf("no mode %q: there are %s", name, strings.Join(names, ", "))
	}
	var line []string // from the first parent on
	for m := info; ; m, _ = t.mode(m.Parent) {
		if slices.Contains(line, m.Name) {
			return nil, fmt.Errorf("mode %s is its own parent", name)
		}
		line = append([]string{m.Name}, line...)
		if m.Parent == "" {
			break
		}
		if _, ok := t.mode(m.Parent); !ok {
			return nil, fmt.Errorf("mode %s: no parent %q", m.Name, m.Parent)
		}
	}
	m := &Mode{Info: info, values: map[string]string{}}
	for _, k := range t.Keys {
		for _, from := range line {
			if v, ok := t.Values[from][k.Name]; ok {
				m.values[k.Name] = v
			}
			if v, ok := t.Values[from][k.Name+"@"+platform]; ok {
				m.values[k.Name] = v
			}
		}
	}
	return m, nil
}

// Chromium is the built-in mode Default here.
var Chromium = sync.OnceValue(func() *Mode {
	m, err := Builtin().Mode(Default, Platform())
	if err != nil {
		panic("mode: " + err.Error())
	}
	return m
})

// Get is the value of key; one to ask for that wasn't (see On) is what the
// mode has instead. A nil m is Chromium.
func (m *Mode) Get(key string) string {
	if m == nil {
		m = Chromium()
	}
	return strings.TrimPrefix(m.values[key], ask)
}

// Bool is whether the value of key is "true".
func (m *Mode) Bool(key string) bool { return m.Get(key) == "true" }

// Int is the value of key as a number; one that isn't a number is Chromium's.
func (m *Mode) Int(key string) int {
	n, err := strconv.Atoi(m.Get(key))
	if err != nil {
		n, _ = strconv.Atoi(Chromium().Get(key))
	}
	return n
}

// UserAgent is the name that the mode gives, the same for every site.
func (m *Mode) UserAgent() string {
	major, _, _ := strings.Cut(m.Get("browser_identity.version"), ".")
	return strings.NewReplacer("{os}", m.Get("browser_identity.os"), "{major}", major, "{arch}", runtime.GOARCH).Replace(m.Get("browser_identity.user_agent"))
}

// Under is the values whose keys begin with prefix, by the rest of the key.
func (m *Mode) Under(prefix string) map[string]string {
	if m == nil {
		m = Chromium()
	}
	out := map[string]string{}
	for k, v := range m.values {
		if rest, ok := strings.CutPrefix(k, prefix); ok {
			out[rest] = strings.TrimPrefix(v, ask)
		}
	}
	return out
}

// Difference is a key that two modes have different values for.
type Difference struct {
	Key
	A, B string
}

// Compare lists what two modes have otherwise on a platform.
func (t *Table) Compare(a, b, platform string) ([]Difference, error) {
	ma, err := t.Mode(a, platform)
	if err != nil {
		return nil, err
	}
	mb, err := t.Mode(b, platform)
	if err != nil {
		return nil, err
	}
	var out []Difference
	for _, k := range t.Keys {
		if va, vb := ma.values[k.Name], mb.values[k.Name]; va != vb {
			out = append(out, Difference{k, va, vb})
		}
	}
	return out, nil
}

// Area is the first part of the names of some settings, and what they are about.
type Area struct{ Name, Meaning string }

// Row is a setting of a mode on a platform, or on all of them ("any").
type Row struct {
	Mode string
	Key
	Platform, Value string
}

// Rows are all settings of all modes, with those that modes have from their
// parents.
func (t *Table) Rows() (out []Row, err error) {
	for _, info := range t.Modes {
		var on []*Mode
		for _, p := range platforms {
			m, err := t.Mode(info.Name, p)
			if err != nil {
				return nil, err
			}
			on = append(on, m)
		}
		for _, k := range t.Keys {
			if n, ok := t.Notes[info.Name][k.Name]; ok {
				k.Note = n
			}
			if a := on[0].values[k.Name]; a == on[1].values[k.Name] && a == on[2].values[k.Name] {
				out = append(out, Row{info.Name, k, "any", a})
				continue
			}
			for i, p := range platforms {
				out = append(out, Row{info.Name, k, p, on[i].values[k.Name]})
			}
		}
	}
	return out, nil
}

// With is m with another value for key.
func (m *Mode) With(key, value string) *Mode {
	if m == nil {
		m = Chromium()
	}
	c := &Mode{Info: m.Info, values: maps.Clone(m.values), memory: m.memory}
	c.values[key] = value
	return c
}

// ask begins a value that the computer is asked for. The rest is what it is
// where the computer can't say.
const ask = "ask, else "

// Computer is what is asked of the computer. Zero and "" are not known.
type Computer struct {
	Memory uint64 // physical, in bytes
	System string // the system's version
	Disk   int64  // bytes of the disk that godeep.db is on
}

// On is m with the computer's own values where the mode says "ask".
func (m *Mode) On(c Computer) *Mode {
	if m == nil {
		m = Chromium()
	}
	for key, value := range map[string]string{
		"navigator.device_memory":       deviceMemory(c.Memory),
		"client_hints.platform_version": c.System,
		"storage.quota_bytes":           reportedQuota(c.Disk),
	} {
		if value != "" && strings.HasPrefix(m.values[key], ask) {
			m = m.With(key, value)
		}
	}
	return &Mode{Info: m.Info, values: m.values, memory: c.Memory}
}

// Most is the value of key, a number of things that take each bytes, or as many
// as fit in the part 1/share of the computer's memory if that's less: everything
// is in one address space, so a page must not get to take all of it. A value
// that isn't a number is no limit of its own. least is always allowed, and all
// there is where the memory isn't known.
func (m *Mode) Most(key string, each, share uint64, least int) int {
	n, err := strconv.Atoi(m.Get(key))
	if err != nil {
		n = math.MaxInt
	}
	room := 0
	if m != nil {
		room = int(m.memory / share / each)
	}
	return min(n, max(room, least))
}

// ScriptMemory is how much the scripts of one page or worker may hold, in bytes,
// as V8 has it (Heap::OldGenerationSizeFromPhysicalMemory): half of the memory,
// from 256 MB to the value of limits.script_memory_megabytes. all is what the
// program may have before each gets less: here all pages are in one. Both are 0
// where the memory isn't known.
func (m *Mode) ScriptMemory() (limit, all uint64) {
	if m == nil || m.memory == 0 {
		return 0, 0
	}
	return uint64(m.Most("limits.script_memory_megabytes", 1<<20, 2, 256)) << 20, m.memory / 4 * 3
}

// deviceMemory is Chromium's ApproximatedDeviceMemory: the closest power of
// two of the memory in MiB, in GB from 2 to 32.
func deviceMemory(bytes uint64) string {
	mb := bytes >> 20
	if mb == 0 {
		return ""
	}
	low := uint64(1) << (bits.Len64(mb) - 1)
	if mb-low > 2*low-mb {
		low *= 2
	}
	return strconv.FormatUint(min(max(low/1024, 2), 32), 10)
}

// reportedQuota is Chromium's CalculateReportedQuota without what the site
// uses: 10 GiB, or on a smaller disk its size in whole GiB.
func reportedQuota(disk int64) string {
	if disk <= 0 {
		return ""
	}
	return strconv.FormatInt(min((disk+1<<30-1)>>30, 10)<<30, 10)
}

// areasBefore are the names that areas had until 2026-12-24.
var areasBefore = map[string]string{
	"identity": "browser_identity", "hints": "client_hints", "pref": "preference", "site": "site_permission",
	"permission": "permission_answer", "network": "network_quality", "pinned": "compared_with",
}

// RenamedSetting is the name now of a setting that a database has.
func RenamedSetting(name string) string {
	area, rest, _ := strings.Cut(name, ".")
	if now, ok := areasBefore[area]; ok {
		return now + "." + rest
	}
	return name
}

// WithoutPreferences is all values as one text, but for those that a person
// changes in the settings: two modes with the same text are one browser.
func (m *Mode) WithoutPreferences() string {
	all := m.Under("")
	maps.DeleteFunc(all, func(k, _ string) bool { return strings.HasPrefix(k, "preference.") })
	return fmt.Sprint(all)
}

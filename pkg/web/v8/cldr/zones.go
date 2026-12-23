package cldr

import (
	"strconv"
	"strings"
	"time"
)

// This file names the time in a time zone, as ICU's TimeZoneFormat does.

// daylight returns the standard offset at t in seconds and what daylight
// saving adds to it. The tz database has summer time as the standard one for
// some zones, such as Ireland, with less in winter. ICU does not.
func daylight(t time.Time) (raw, save int) {
	_, off := t.Zone()
	start, end := t.ZoneBounds()
	near := func(d time.Time) (int, bool) {
		if d.IsZero() || d.Sub(t).Abs() > 300*24*time.Hour {
			return 0, false
		}
		_, o := d.Zone()
		return o, d.IsDST() != t.IsDST()
	}
	other, ok := off, false
	if !end.IsZero() {
		if o, is := near(end); is {
			other, ok = o, true
		}
	}
	if !start.IsZero() {
		if o, is := near(start.Add(-time.Second)); is {
			other, ok = min(other, o), true
		}
	}
	if !ok && t.IsDST() {
		return off - 3600, 3600
	}
	return min(other, off), max(off-other, 0)
}

// metazone returns the name of the group of zones that id is in at t, which
// have the same time.
func metazone(id string, t time.Time) string {
	at := t.Unix() / 60
	for _, e := range strings.Split(load().uses[id], ";") {
		f := strings.Split(e, ",")
		if len(f) == 3 {
			from, _ := strconv.ParseInt(f[1], 10, 64)
			to, _ := strconv.ParseInt(f[2], 10, 64)
			if at < from || at >= to {
				continue
			}
		}
		return f[0]
	}
	return ""
}

// ZoneName names the time t of the zone that ICU calls id, or of a zone with
// just an offset if that is empty. style is an option of Intl.DateTimeFormat's
// timeZoneName. digits reports that the name is an offset, whose digits are
// still to be those of the language.
func (l *Locale) ZoneName(id string, t time.Time, style string) (name string, digits bool) {
	raw, save := daylight(t)
	width := "s"
	if strings.HasPrefix(style, "long") {
		width = "l"
	}
	if id != "" {
		switch style {
		case "long", "short":
			kind := "s"
			if save != 0 {
				kind = "d"
			}
			name = l.zoneText(id, t, width+kind)
		case "longGeneric", "shortGeneric":
			if name = l.genericName(id, t, width, raw, save); name == "" {
				name = l.locationName(id)
			}
		}
		if name != "" {
			return name, false
		}
	}
	return l.offsetName(raw+save, width == "s"), true
}

func zoneKey(id string) string { return "/" + strings.ReplaceAll(id, "/", ":") + "/" }

// zoneText returns the name of a kind for a zone at a time: its own, or that
// of its group.
func (l *Locale) zoneText(id string, t time.Time, kind string) string {
	if s := l.Get(ZoneNames, zoneKey(id)+kind); s != "" {
		return s
	}
	if m := metazone(id, t); m != "" {
		return l.Get(ZoneNames, "/meta:"+m+"/"+kind)
	}
	return ""
}

// genericName returns a name that is the same in summer and winter.
func (l *Locale) genericName(id string, t time.Time, width string, raw, save int) string {
	if s := l.Get(ZoneNames, zoneKey(id)+width+"g"); s != "" {
		return s
	}
	m := metazone(id, t)
	if m == "" {
		return ""
	}
	name := l.Get(ZoneNames, "/meta:"+m+"/"+width+"g")
	if save == 0 {
		// Without daylight saving in the half year before and after, the
		// standard name serves.
		const half = 184 * 24 * time.Hour
		start, end := t.ZoneBounds()
		saves := func(at time.Time) bool { _, s := daylight(at); return s != 0 }
		if !(!start.IsZero() && t.Sub(start) < half && saves(start.Add(-time.Second))) && !(!end.IsZero() && end.Sub(t) < half && saves(end)) {
			if s := l.zoneText(id, t, width+"s"); s != "" && !strings.EqualFold(s, name) {
				return s
			}
		}
	}
	if name == "" {
		return ""
	}
	tables := load()
	region := func(r string) string {
		if z := tables.golden[m+"/"+r]; z != "" {
			return z
		}
		return tables.golden[m+"/001"]
	}
	if golden := region(l.region()); golden != "" && golden != id {
		z, err := time.LoadLocation(golden)
		if err != nil {
			return name
		}
		wall := t.Add(time.Duration(raw+save) * time.Second).UTC()
		if r, s := daylight(time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, z)); r != raw || s != save {
			// The time differs from that of the group: say where it is.
			place := ""
			if c := tables.regions[id]; c != "" && region(c) == id {
				place = l.Get(Names, "r/"+c)
			}
			if place == "" {
				place = l.city(id)
			}
			return fill(l.Get(ZoneNames, "/fallbackFormat"), place, name)
		}
	}
	return name
}

func (l *Locale) region() string {
	t := Tag{}
	f := strings.Split(l.Name, "_")
	t.Lang = f[0]
	for _, x := range f[1:] {
		if len(x) == 4 {
			t.Script = x
		} else {
			t.Region = x
		}
	}
	if t.Region == "" {
		t, _ = t.Maximize()
	}
	return t.Region
}

func (l *Locale) city(id string) string {
	if s := l.Get(ZoneNames, zoneKey(id)+"ec"); s != "" {
		return s
	}
	return strings.ReplaceAll(id[strings.LastIndexByte(id, '/')+1:], "_", " ")
}

// locationName names the time by the country or the city.
func (l *Locale) locationName(id string) string {
	c := load().regions[id]
	if c == "" {
		return ""
	}
	place := ""
	if load().primary[c] == id {
		place = l.Get(Names, "r/"+c)
	}
	if place == "" {
		place = l.city(id)
	}
	return strings.Replace(l.Get(ZoneNames, "/regionFormat"), "{0}", place, 1)
}

// offsetName writes an offset in seconds, such as GMT+5:30.
func (l *Locale) offsetName(off int, short bool) string {
	if zero := strings.TrimSpace(strings.Replace(l.Get(ZoneNames, "/gmtFormat"), "{0}", "", 1)); off == 0 {
		return zero // gmtZeroFormat is this in every language but a few
	}
	pattern, minus, _ := strings.Cut(l.Get(ZoneNames, "/hourFormat"), ";")
	if off < 0 {
		off, pattern = -off, minus
	}
	h, m, s := off/3600, off/60%60, off%60
	i, j := strings.LastIndexByte(pattern, 'H'), strings.Index(pattern, "mm")
	if i < 0 || j < i {
		return ""
	}
	pre, sep, suf := strings.TrimRight(pattern[:i], "H"), pattern[i+1:j], pattern[j+2:]
	two := func(n int) string { return strconv.Itoa(n/10) + strconv.Itoa(n%10) }
	hours := two(h)
	if short {
		hours = strconv.Itoa(h)
	}
	switch {
	case s != 0:
		hours += sep + two(m) + sep + two(s) + suf
	case m != 0 || !short:
		hours += sep + two(m) + suf
	}
	return strings.Replace(l.Get(ZoneNames, "/gmtFormat"), "{0}", pre+hours, 1)
}

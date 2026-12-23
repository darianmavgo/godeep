package temporal

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// Parsed is a date, time or both read from a string.
type Parsed struct {
	Date     Date
	HasDate  bool
	NoYear   bool // MM-DD
	NoDay    bool // YYYY-MM
	Time     *Time
	Offset   Offsets
	Zone     string // the time zone in brackets
	Calendar string
}

// scan reads a string from the left. After a failure ok is false.
type scan struct {
	s  string
	ok bool
}

func (p *scan) peek(i int) byte {
	if i < len(p.s) {
		return p.s[i]
	}
	return 0
}

func (p *scan) take(c byte) bool {
	if p.peek(0) == c && p.s != "" {
		p.s = p.s[1:]
		return true
	}
	return false
}

func (p *scan) num(n int) int {
	if len(p.s) < n || !digits(p.s[:n]) {
		p.ok = false
		return 0
	}
	v, _ := strconv.Atoi(p.s[:n])
	p.s = p.s[n:]
	return v
}

func (p *scan) year() int {
	c := p.peek(0)
	if c != '+' && c != '-' {
		return p.num(4)
	}
	p.s = p.s[1:]
	y := p.num(6)
	if c == '-' {
		if y == 0 {
			p.ok = false
		}
		y = -y
	}
	return y
}

func (p *scan) digit() bool { c := p.peek(0); return c >= '0' && c <= '9' }

// fraction reads up to nine decimals as nanoseconds.
func (p *scan) fraction() int64 {
	if p.peek(0) != '.' && p.peek(0) != ',' {
		return 0
	}
	n := 1
	for c := p.peek(n); c >= '0' && c <= '9'; c = p.peek(n) {
		n++
	}
	if n == 1 || n > 10 {
		p.ok = false
		return 0
	}
	v, _ := strconv.ParseInt((p.s[1:n] + "000000000")[:9], 10, 64)
	p.s = p.s[n:]
	return v
}

// clock reads HH, HH:MM, HH:MM:SS.fff or the same without colons.
func (p *scan) clock() (h, m, s int, ns int64, parts int) {
	h = p.num(2)
	parts = 1
	colon := p.peek(0) == ':'
	if !p.ok || !colon && !p.digit() {
		return
	}
	next := func() bool {
		if colon {
			return p.take(':')
		}
		return p.digit()
	}
	next()
	m = p.num(2)
	parts = 2
	if !p.ok || !next() {
		return
	}
	s = p.num(2)
	parts = 3
	ns = p.fraction()
	return
}

// offset reads an offset such as +05:30. sub is set if it has seconds.
func offset(s string) (ns int64, sub bool, rest string, ok bool) {
	p := &scan{s[1:], true}
	h, m, sec, f, parts := p.clock()
	if !p.ok || h > 23 || m > 59 || sec > 59 {
		return 0, false, "", false
	}
	ns = int64(h)*nsHour + int64(m)*nsMinute + int64(sec)*nsSecond + f
	if s[0] == '-' {
		ns = -ns
	}
	return ns, parts == 3, p.s, true
}

// ParseOffset reads a whole string as an offset.
func ParseOffset(s string) (Offsets, error) {
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if ns, sub, rest, ok := offset(s); ok && rest == "" {
			return Offsets{Has: true, Ns: ns, Minutes: !sub}, nil
		}
	}
	return Offsets{}, rangeErr("Invalid offset: %s", s)
}

func (p *scan) time(r *Parsed) {
	h, m, s, ns, _ := p.clock()
	if s == 60 {
		s = 59
	}
	if h > 23 || m > 59 || s > 59 {
		p.ok = false
		return
	}
	t := TimeOf(int64(h)*nsHour + int64(m)*nsMinute + int64(s)*nsSecond + ns)
	r.Time = &t
	switch p.peek(0) {
	case 'Z', 'z':
		p.s = p.s[1:]
		r.Offset = Offsets{Has: true, Exact: true}
	case '+', '-':
		ns, sub, rest, ok := offset(p.s)
		p.s, p.ok = rest, p.ok && ok
		r.Offset = Offsets{Has: true, Ns: ns, Minutes: !sub}
	}
}

func zoneName(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '+' || s[0] == '-' {
		_, sub, rest, ok := offset(s)
		return ok && !sub && rest == ""
	}
	for _, part := range strings.Split(s, "/") {
		for i := 0; i < len(part); i++ {
			c := part[i]
			alpha := c|0x20 >= 'a' && c|0x20 <= 'z' || c == '.' || c == '_'
			if !alpha && (i == 0 || !(c >= '0' && c <= '9' || c == '-' || c == '+')) {
				return false
			}
		}
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// annotations reads the parts in brackets: a time zone, then key=value.
func (p *scan) annotations(r *Parsed) {
	first := true
	cals, critical := 0, false
	for p.ok && p.take('[') {
		in, rest, ok := strings.Cut(p.s, "]")
		if p.s = rest; !ok {
			p.ok = false
			return
		}
		must := strings.HasPrefix(in, "!")
		in = strings.TrimPrefix(in, "!")
		k, v, eq := strings.Cut(in, "=")
		switch {
		case !eq:
			if !first || !zoneName(in) {
				p.ok = false
			}
			r.Zone = in
		default:
			for i := 0; i < len(k); i++ {
				c := k[i]
				if !(c >= 'a' && c <= 'z' || c == '_' || i > 0 && (c >= '0' && c <= '9' || c == '-')) {
					p.ok = false
				}
			}
			for _, w := range strings.Split(v, "-") {
				if w == "" || !alnum(w) {
					p.ok = false
				}
			}
			if k == "" {
				p.ok = false
			}
			if k == "u-ca" {
				if cals++; cals == 1 {
					r.Calendar = v
				}
				critical = critical || must
			} else if must {
				p.ok = false
			}
		}
		first = false
	}
	if cals > 1 && critical {
		p.ok = false
	}
}

func alnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z') {
			return false
		}
	}
	return true
}

func (p *scan) date(r *Parsed) {
	r.HasDate = true
	r.Date.Year = p.year()
	dash := p.take('-')
	r.Date.Month = p.num(2)
	if dash != (p.peek(0) == '-') {
		p.ok = false
	}
	if dash {
		p.take('-')
	}
	r.Date.Day = p.num(2)
	p.ok = p.ok && r.Date.valid()
}

func parseDateTime(s string) (r Parsed, ok bool) {
	p := &scan{s, true}
	p.date(&r)
	if c := p.peek(0); p.ok && (c == 'T' || c == 't' || c == ' ') {
		p.s = p.s[1:]
		p.time(&r)
	}
	p.annotations(&r)
	return r, p.ok && p.s == ""
}

// ParseDateTime reads a date with an optional time, offset, time zone and
// calendar.
func ParseDateTime(s string) (Parsed, error) {
	r, ok := parseDateTime(s)
	if !ok {
		return r, rangeErr("Invalid date and time: %s", s)
	}
	return r, nil
}

func parseMonth(s string) (r Parsed, ok bool) {
	p := &scan{s, true}
	r.HasDate, r.NoDay = true, true
	r.Date.Year = p.year()
	p.take('-')
	r.Date.Month, r.Date.Day = p.num(2), 1
	p.annotations(&r)
	return r, p.ok && p.s == "" && r.Date.valid()
}

func parseMonthDay(s string) (r Parsed, ok bool) {
	p := &scan{strings.TrimPrefix(s, "--"), true}
	r.HasDate, r.NoYear = true, true
	r.Date.Year, r.Date.Month = 1972, p.num(2)
	p.take('-')
	r.Date.Day = p.num(2)
	p.annotations(&r)
	return r, p.ok && p.s == "" && r.Date.valid()
}

func isoOnly(r Parsed) bool { return r.Calendar == "" || asciiLower(r.Calendar) == "iso8601" }

// ParseMonth reads a string for PlainYearMonth.
func ParseMonth(s string) (Parsed, error) {
	if r, ok := parseDateTime(s); ok {
		return r, nil
	}
	if r, ok := parseMonth(s); ok && isoOnly(r) {
		return r, nil
	}
	return Parsed{}, rangeErr("Invalid year and month: %s", s)
}

// ParseMonthDay reads a string for PlainMonthDay.
func ParseMonthDay(s string) (Parsed, error) {
	if r, ok := parseDateTime(s); ok {
		return r, nil
	}
	if r, ok := parseMonthDay(s); ok && isoOnly(r) {
		return r, nil
	}
	return Parsed{}, rangeErr("Invalid month and day: %s", s)
}

func parseTime(s string) (r Parsed, ok bool) {
	p := &scan{s, true}
	t := p.take('T') || p.take('t')
	p.time(&r)
	if p.ok && !t {
		// Without the T it must not read as a date too.
		bare, _, _ := strings.Cut(s, "[")
		_, a := parseMonth(bare)
		_, b := parseMonthDay(bare)
		p.ok = !a && !b
	}
	p.annotations(&r)
	return r, p.ok && p.s == ""
}

// ParseTime reads a string for PlainTime.
func ParseTime(s string) (Time, error) {
	r, ok := parseTime(s)
	if !ok {
		r, ok = parseDateTime(s)
	}
	if !ok || r.Time == nil || r.Offset.Exact {
		return Time{}, rangeErr("Invalid time: %s", s)
	}
	return *r.Time, nil
}

// anyForm reads any of the string forms.
func anyForm(s string) (Parsed, bool) {
	for _, f := range []func(string) (Parsed, bool){parseDateTime, parseTime, parseMonth, parseMonthDay} {
		if r, ok := f(s); ok {
			return r, true
		}
	}
	return Parsed{}, false
}

// ParseCalendar reads a calendar's name or takes it from a date's string.
func ParseCalendar(s string) (*Calendar, error) {
	if c, err := CalendarByID(s); err == nil {
		return c, nil
	}
	r, ok := anyForm(s)
	if !ok {
		return nil, rangeErr("Invalid calendar: %s", s)
	}
	return r.CalendarOrISO()
}

// CalendarOrISO is the calendar named in the string, or ISO.
func (r Parsed) CalendarOrISO() (*Calendar, error) {
	if r.Calendar == "" {
		return ISO, nil
	}
	return CalendarByID(r.Calendar)
}

// ParseZone reads a time zone's name or takes it from a time's string.
func ParseZone(s string) (*Zone, error) {
	if zoneName(s) {
		return ZoneByID(s)
	}
	r, ok := anyForm(s)
	switch {
	case ok && r.Zone != "":
		return ZoneByID(r.Zone)
	case ok && r.Offset.Exact:
		return UTC, nil
	case ok && r.Offset.Has && r.Offset.Minutes:
		return ZoneByID(FormatOffset(r.Offset.Ns))
	}
	return nil, rangeErr("Invalid time zone: %s", s)
}

// ParseDuration reads an ISO 8601 duration.
func ParseDuration(s string) (Duration, error) {
	var d Duration
	bad := rangeErr("Invalid duration: %s", s)
	p := s
	sign := 1.0
	if p != "" && (p[0] == '-' || p[0] == '+') {
		if p[0] == '-' {
			sign = -1
		}
		p = p[1:]
	}
	if p == "" || p[0]|0x20 != 'p' {
		return d, bad
	}
	p = p[1:]
	date, clock, hasT := p, "", false
	if i := strings.IndexAny(p, "Tt"); i >= 0 {
		date, clock, hasT = p[:i], p[i+1:], true
	}
	if date == "" && clock == "" || hasT && clock == "" {
		return d, bad
	}
	read := func(s, letters string, first Unit) bool {
		for u := first; s != ""; {
			n := 0
			for n < len(s) && s[n] >= '0' && s[n] <= '9' {
				n++
			}
			if n == 0 {
				return false
			}
			v, _ := strconv.ParseFloat(s[:n], 64)
			s = s[n:]
			frac := ""
			if s != "" && (s[0] == '.' || s[0] == ',') {
				for n = 1; n < len(s) && s[n] >= '0' && s[n] <= '9'; n++ {
				}
				frac, s = s[1:n], s[n:]
				if frac == "" || len(frac) > 9 || first == Year {
					return false
				}
			}
			if s == "" {
				return false
			}
			i := strings.IndexByte(letters[u-first:], s[0]&^0x20)
			if i < 0 {
				return false
			}
			u += Unit(i)
			d[u] = v
			s = s[1:]
			if frac != "" {
				f, _ := strconv.ParseInt((frac + "000000000")[:9], 10, 64)
				ns := f * (u.Nanos() / nsSecond)
				for k := u + 1; k <= Nanosecond; k++ {
					d[k] = float64(ns / k.Nanos())
					ns %= k.Nanos()
				}
				return s == ""
			}
			u++
			if int(u-first) >= len(letters) && s != "" {
				return false
			}
		}
		return true
	}
	if !read(date, "YMWD", Year) || !read(clock, "HMS", Hour) {
		return d, bad
	}
	for i := range d {
		d[i] = math.Copysign(d[i], sign)
	}
	return d.Check()
}

// String writes a date as YYYY-MM-DD.
func (d Date) String() string {
	return fmt.Sprintf("%s-%02d-%02d", YearString(d.Year), d.Month, d.Day)
}

// YearString writes a year with four digits, or a sign and six.
func YearString(y int) string {
	if y >= 0 && y <= 9999 {
		return fmt.Sprintf("%04d", y)
	}
	return fmt.Sprintf("%+07d", y)
}

// Format writes a time as HH:MM:SS with digits decimals; see Precision.
func (t Time) Format(digits int) string {
	s := fmt.Sprintf("%02d:%02d", t.Hour, t.Minute)
	if digits == -2 {
		return s
	}
	return s + fmt.Sprintf(":%02d", t.Second) + fraction(t.Nanos()%nsSecond, digits)
}

// CalendarSuffix is the calendar's part of a string. show is "auto",
// "always", "never" or "critical".
func CalendarSuffix(c *Calendar, show string) string {
	switch {
	case show == "never" || show == "auto" && c == ISO:
		return ""
	case show == "critical":
		return "[!u-ca=" + c.ID + "]"
	}
	return "[u-ca=" + c.ID + "]"
}

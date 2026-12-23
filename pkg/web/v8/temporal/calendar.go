package temporal

import (
	"fmt"
	"strings"
)

// maxYear bounds the years calendars are asked about; ISO years beyond
// ±271821 are out of range anyway.
const maxYear = 1000000

// lunarYear is a year whose months come from a table: the day it starts
// (from 1970-01-01), a bit for each month of 30 days, and the number of the
// month that a leap month follows.
type lunarYear struct {
	start int
	long  int
	leap  int
}

// year describes one year of a calendar.
type year struct {
	start   int   // days from 1970-01-01
	months  []int // their lengths
	leapMon int   // the month that a leap month follows, or 0
	leap    bool
}

func (y year) length() int {
	n := 0
	for _, m := range y.months {
		n += m
	}
	return n
}

// code is the month code of the month with ordinal m.
func (y year) code(m int) string {
	switch {
	case y.leapMon == 0 || m <= y.leapMon:
		return fmt.Sprintf("M%02d", m)
	case m == y.leapMon+1:
		return fmt.Sprintf("M%02dL", m-1)
	}
	return fmt.Sprintf("M%02d", m-1)
}

// ordinal finds a month by its code, or returns 0.
func (y year) ordinal(num int, leap bool) int {
	n := num
	switch {
	case leap && y.leapMon != num:
		return 0
	case leap || y.leapMon != 0 && num > y.leapMon:
		n++
	}
	if n > len(y.months) {
		return 0
	}
	return n
}

// Calendar is one of the calendars that Temporal supports.
type Calendar struct {
	ID    string
	eras  bool
	year  func(y int) year
	epoch int     // the start of year 1
	mean  float64 // the mean length of a year
	era   func(d Date, y int) (string, int)
	from  func(era string, ey int) (int, bool)
}

// CalDate is a date in a calendar.
type CalDate struct {
	Era              string // "" if the calendar has none
	EraYear          int
	Year, Month, Day int
	Code             string
	YearDay          int
	DaysInMonth      int
	DaysInYear       int
	MonthsInYear     int
	Leap             bool
}

const rd1970 = 719163 // 1970-01-01 as a day of the common era

var (
	isoMonths     = []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	isoLeapMonths = []int{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
)

func isoYear(y int) year {
	r := year{start: Date{y, 1, 1}.Days(), months: isoMonths}
	if isLeap(y) {
		r.months, r.leap = isoLeapMonths, true
	}
	return r
}

func gregorian(id string, off int, era func(Date, int) (string, int), from func(string, int) (int, bool)) *Calendar {
	return &Calendar{ID: id, eras: era != nil, year: func(y int) year { return isoYear(y + off) }, epoch: Date{1 + off, 1, 1}.Days(), mean: 365.2425, era: era, from: from}
}

// oneEra is for calendars that count all years in one era.
func oneEra(name string) (func(Date, int) (string, int), func(string, int) (int, bool)) {
	return func(_ Date, y int) (string, int) { return name, y }, func(e string, y int) (int, bool) { return y, e == name }
}

// twoEras is for calendars that count years backwards before year 1.
func twoEras(after, before string) (func(Date, int) (string, int), func(string, int) (int, bool)) {
	return func(_ Date, y int) (string, int) {
			if y > 0 {
				return after, y
			}
			return before, 1 - y
		}, func(e string, y int) (int, bool) {
			if e == before {
				return 1 - y, true
			}
			return y, e == after
		}
}

var japaneseEras = []struct {
	name  string
	start Date
}{
	{"reiwa", Date{2019, 5, 1}}, {"heisei", Date{1989, 1, 8}}, {"showa", Date{1926, 12, 25}},
	{"taisho", Date{1912, 7, 30}}, {"meiji", Date{1873, 1, 1}},
}

func eraBase(name string, start Date) int {
	if name == "meiji" { // the calendar was adopted in its 6th year
		return 1867
	}
	return start.Year - 1
}

func commonEra(e string, y int) (int, bool) {
	switch e {
	case "ce", "ad":
		return y, true
	case "bce", "bc":
		return 1 - y, true
	}
	return 0, false
}

func ceEra(_ Date, y int) (string, int) {
	if y > 0 {
		return "ce", y
	}
	return "bce", 1 - y
}

// coptic years have 12 months of 30 days and a short 13th; off is the
// number of the year that starts the era of the martyrs, less 1.
func coptic(id string, epochRD, off int, era func(Date, int) (string, int), from func(string, int) (int, bool)) *Calendar {
	short := []int{30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 5}
	long := []int{30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 6}
	at := func(y int) year {
		y -= off
		r := year{start: epochRD - rd1970 + 365*(y-1) + floorDiv(y, 4), months: short}
		if floorMod(y+1, 4) == 0 {
			r.months, r.leap = long, true
		}
		return r
	}
	return &Calendar{ID: id, eras: true, year: at, epoch: at(1).start, mean: 365.25, era: era, from: from}
}

func hebrewElapsed(y int) int {
	m := floorDiv(235*y-234, 19)
	d := 29*m + floorDiv(12084+13753*m, 25920)
	if floorMod(3*(d+1), 7) < 3 {
		d++
	}
	return d
}

func hebrewStart(y int) int {
	a, b, c := hebrewElapsed(y-1), hebrewElapsed(y), hebrewElapsed(y+1)
	switch {
	case c-b == 356:
		b += 2
	case b-a == 382:
		b++
	}
	return b - 1373427 - rd1970
}

func hebrewYear(y int) year {
	r := year{start: hebrewStart(y)}
	n := hebrewStart(y+1) - r.start
	r.months = []int{30, 29, 30, 29, 30}
	if n%10 == 5 {
		r.months[1] = 30
	}
	if n%10 == 3 {
		r.months[2] = 29
	}
	if n > 360 {
		r.leap, r.leapMon = true, 5
		r.months = append(r.months, 30)
	}
	r.months = append(r.months, 29, 30, 29, 30, 29, 30, 29)
	return r
}

func indianYear(y int) year {
	r := year{start: Date{y + 78, 3, 22}.Days(), months: []int{30, 31, 31, 31, 31, 31, 30, 30, 30, 30, 30, 30}}
	if isLeap(y + 78) {
		r.start--
		r.months[0], r.leap = 31, true
	}
	return r
}

// The 33-year rule makes these years leap, but the year after is.
var persianNonLeap = map[int]bool{}

func init() {
	for _, y := range []int{
		1502, 1601, 1634, 1667, 1700, 1733, 1766, 1799, 1832, 1865, 1898, 1931, 1964, 1997, 2030, 2059,
		2063, 2096, 2129, 2158, 2162, 2191, 2195, 2224, 2228, 2257, 2261, 2290, 2294, 2323, 2327, 2356,
		2360, 2389, 2393, 2422, 2426, 2455, 2459, 2488, 2492, 2521, 2525, 2554, 2558, 2587, 2591, 2620,
		2624, 2653, 2657, 2686, 2690, 2719, 2723, 2748, 2752, 2756, 2781, 2785, 2789, 2818, 2822, 2847,
		2851, 2855, 2880, 2884, 2888, 2913, 2917, 2921, 2946, 2950, 2954, 2979, 2983, 2987,
	} {
		persianNonLeap[y] = true
	}
}

func persianStart(y int) int {
	n := 226896 - rd1970 - 1 + 365*(y-1) + floorDiv(8*y+21, 33)
	if persianNonLeap[y-1] {
		n--
	}
	return n
}

func persianYear(y int) year {
	r := year{start: persianStart(y), months: []int{31, 31, 31, 31, 31, 31, 30, 30, 30, 30, 30, 29}}
	if persianStart(y+1)-r.start == 366 {
		r.months[11], r.leap = 30, true
	}
	return r
}

// tabular is the arithmetic Islamic calendar with 11 leap years in 30.
func tabular(epochRD int) func(int) year {
	return func(y int) year {
		r := year{start: epochRD - rd1970 + 354*(y-1) + floorDiv(3+11*y, 30), months: []int{30, 29, 30, 29, 30, 29, 30, 29, 30, 29, 30, 29}}
		if floorMod(14+11*y, 30) < 11 {
			r.months[11], r.leap = 30, true
		}
		return r
	}
}

func fromTable(t lunarYear, n int) year {
	r := year{start: t.start, months: make([]int, n), leapMon: t.leap}
	for i := range r.months {
		r.months[i] = 29 + t.long>>i&1
	}
	return r
}

func ummAlQuraYear(y int) year {
	if i := y - 1300; i >= 0 && i < len(ummAlQura) {
		r := fromTable(ummAlQura[i], 12)
		r.leap = r.length() == 355
		return r
	}
	return tabular(227015)(y)
}

func islamic(id string, f func(int) year) *Calendar {
	era, from := twoEras("ah", "bh")
	return &Calendar{ID: id, eras: true, year: f, epoch: f(1).start, mean: 354.36667, era: era, from: from}
}

// lunisolar is the Chinese calendar or the Korean one, by the related ISO
// year. Outside the tables the months follow the mean sun and moon.
func lunisolar(id string, table []lunarYear, msAfter int64) *Calendar {
	f := func(y int) year {
		var t lunarYear
		if i := y - 1912; i >= 0 && i < len(table) {
			t = table[i]
		} else if i := y - 1900; i >= 0 && i < len(qingYears) {
			t = qingYears[i]
		} else if y > 1912 {
			t = meanLunarYear(y, msAfter)
		} else {
			t = meanLunarYear(y, msDay*1397/180/24)
		}
		n := 12
		if t.leap > 0 {
			n = 13
		}
		r := fromTable(t, n)
		r.leap = t.leap > 0
		return r
	}
	return &Calendar{ID: id, year: f, epoch: f(1).start, mean: 365.2425}
}

const msDay = int64(86400000)

// meanLunarYear works out a lunisolar year from the mean lengths of the
// solar terms and the month, as ICU 4X does.
func meanLunarYear(y int, off int64) lunarYear {
	const (
		yearLen = msDay * 146097 / 400
		term    = msDay * 146097 / 400 / 12
		month   = int64(2551442876) // 29.5305888531 days
	)
	day := func(ms int64) int { return int(floorDiv64(ms, msDay)) }
	onOrBefore := func(d int, base, length int64) int64 {
		return base + floorDiv64(int64(d)*msDay-base+msDay-1, length)*length
	}
	solstice := int64(Date{1999, 12, 22}.Days())*msDay + (7*60+44)*60000 + off
	moon := int64(Date{2000, 1, 6}.Days())*msDay + (18*60+14)*60000 + off
	sun := onOrBefore(Date{y, 1, 1}.Days()-1, solstice, yearLen)
	a := onOrBefore(day(sun), moon, month)
	b := a + month
	n, leap := -2, false
	step := func() (isLeap bool) {
		if day(b) <= day(sun) && !leap {
			leap, isLeap = true, true
		} else {
			n++
			sun += term
		}
		a, b = b, b+month
		return
	}
	for n < 0 || day(b) <= day(sun) && !leap {
		step()
	}
	r := lunarYear{start: day(a)}
	for i := 0; n < 12 || day(b) <= day(sun) && !leap; i++ {
		if day(b)-day(a) == 30 {
			r.long |= 1 << i
		}
		if m := n; step() {
			r.leap = m
		}
	}
	return r
}

// ISO is the ISO 8601 calendar.
var ISO = gregorian("iso8601", 0, nil, nil)

var calendars = map[string]*Calendar{}

func init() {
	add := func(c *Calendar) { calendars[c.ID] = c }
	add(ISO)
	add(gregorian("gregory", 0, ceEra, commonEra))
	era, from := oneEra("be")
	add(gregorian("buddhist", -543, era, from))
	era, from = twoEras("roc", "broc")
	add(gregorian("roc", 1911, era, from))
	add(gregorian("japanese", 0, func(d Date, y int) (string, int) {
		for _, e := range japaneseEras {
			if d.Compare(e.start) >= 0 {
				return e.name, y - eraBase(e.name, e.start)
			}
		}
		return ceEra(d, y)
	}, func(name string, y int) (int, bool) {
		for _, e := range japaneseEras {
			if e.name == name {
				return y + eraBase(e.name, e.start), true
			}
		}
		return commonEra(name, y)
	}))
	era, from = oneEra("am")
	add(coptic("coptic", 103605, 0, era, from))
	add(coptic("ethiopic", 2796, 0, func(_ Date, y int) (string, int) {
		if y > 0 {
			return "am", y
		}
		return "aa", y + 5500
	}, func(e string, y int) (int, bool) {
		if e == "aa" {
			return y - 5500, true
		}
		return y, e == "am"
	}))
	era, from = oneEra("aa")
	add(coptic("ethioaa", 2796, 5500, era, from))
	era, from = oneEra("am")
	add(&Calendar{ID: "hebrew", eras: true, year: hebrewYear, epoch: hebrewStart(1), mean: 365.2468, era: era, from: from})
	era, from = oneEra("shaka")
	add(&Calendar{ID: "indian", eras: true, year: indianYear, epoch: indianYear(1).start, mean: 365.2425, era: era, from: from})
	era, from = oneEra("ap")
	add(&Calendar{ID: "persian", eras: true, year: persianYear, epoch: persianStart(1), mean: 365.2424, era: era, from: from})
	add(islamic("islamic-civil", tabular(227015)))
	add(islamic("islamic-tbla", tabular(227014)))
	add(islamic("islamic-umalqura", ummAlQuraYear))
	add(lunisolar("chinese", chinaYears, 8*3600000))
	add(lunisolar("dangi", koreaYears, 9*3600000))
	calendars["islamicc"] = calendars["islamic-civil"]
	calendars["ethiopic-amete-alem"] = calendars["ethioaa"]
}

// Calendars lists the calendars' names.
func Calendars() []string {
	var l []string
	for id, c := range calendars {
		if id == c.ID {
			l = append(l, id)
		}
	}
	return l
}

func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, s)
}

// CalendarByID finds a calendar by its name in any case.
func CalendarByID(id string) (*Calendar, error) {
	if c := calendars[asciiLower(id)]; c != nil {
		return c, nil
	}
	return nil, rangeErr("Invalid calendar: %s", id)
}

// HasEras reports whether years can be given with an era.
func (c *Calendar) HasEras() bool { return c.eras }

// find returns the year that contains a day.
func (c *Calendar) find(day int) (int, year) {
	y := 1 + int(float64(day-c.epoch)/c.mean)
	r := c.year(y)
	for r.start > day {
		y--
		r = c.year(y)
	}
	for {
		n := c.year(y + 1)
		if n.start > day {
			return y, r
		}
		y, r = y+1, n
	}
}

// Of converts an ISO date.
func (c *Calendar) Of(d Date) CalDate {
	var r CalDate
	if c == ISO {
		y := isoYear(d.Year)
		r = CalDate{Year: d.Year, Month: d.Month, Day: d.Day, Code: y.code(d.Month), YearDay: d.YearDay(), DaysInMonth: DaysInMonth(d.Year, d.Month), DaysInYear: y.length(), MonthsInYear: 12, Leap: y.leap}
		return r
	}
	day := d.Days()
	y, info := c.find(day)
	r = CalDate{Year: y, YearDay: day - info.start + 1, DaysInYear: info.length(), MonthsInYear: len(info.months), Leap: info.leap}
	n := day - info.start
	for r.Month = 1; n >= info.months[r.Month-1]; r.Month++ {
		n -= info.months[r.Month-1]
	}
	r.Day, r.DaysInMonth, r.Code = n+1, info.months[r.Month-1], info.code(r.Month)
	if c.era != nil {
		r.Era, r.EraYear = c.era(d, y)
	}
	return r
}

// date is the inverse of Of; m must be a month of the year.
func (c *Calendar) date(y, m, d int) Date {
	if c == ISO {
		return Date{y, m, d}
	}
	info := c.year(y)
	n := info.start + d - 1
	for _, l := range info.months[:m-1] {
		n += l
	}
	return DateOf(n)
}

// Fields are the parts of a date in a calendar; nil means not given.
type Fields struct {
	Era                       *string
	EraYear, Year, Month, Day *int
	Code                      *string
}

// ParseCode splits a month code; ok is false if it is not of the form M01
// or M01L.
func ParseCode(s string) (num int, leap, ok bool) {
	if len(s) != 3 && len(s) != 4 || s[0] != 'M' || !digits(s[1:3]) || len(s) == 4 && s[3] != 'L' {
		return 0, false, false
	}
	num = int(s[1]-'0')*10 + int(s[2]-'0')
	leap = len(s) == 4
	return num, leap, num > 0 || leap
}

// need reports missing fields, which are TypeErrors and so come first.
func (c *Calendar) need(f Fields, year, day bool) error {
	if (f.Era == nil) != (f.EraYear == nil) {
		return typeErr("era and eraYear must be provided together")
	}
	if year && f.Year == nil && f.Era == nil {
		return typeErr("Required field year is missing or undefined")
	}
	if day && f.Day == nil {
		return typeErr("Required field day is missing or undefined")
	}
	if f.Month == nil && f.Code == nil {
		return typeErr("Required field month or monthCode is missing or undefined")
	}
	return nil
}

func (c *Calendar) resolveYear(f Fields) (int, error) {
	y := 0
	if f.Era != nil {
		var ok bool
		if y, ok = c.from(*f.Era, *f.EraYear); !ok {
			return 0, rangeErr("Invalid era: %s", *f.Era)
		}
		if f.Year != nil && *f.Year != y {
			return 0, rangeErr("year does not match era and eraYear")
		}
	} else {
		y = *f.Year
	}
	if y > maxYear || y < -maxYear {
		return 0, rangeErr("Year is outside the supported range")
	}
	return y, nil
}

// months is how many months without a leap month a year has.
func (c *Calendar) months() int {
	switch c.ID {
	case "coptic", "ethiopic", "ethioaa":
		return 13
	}
	return 12
}

// month resolves a month code in a year. A leap month that the year lacks is
// the month after it in the Hebrew calendar and the one before elsewhere.
func (c *Calendar) month(y year, code string, constrain bool) (int, error) {
	num, leap, _ := ParseCode(code)
	lunisolar := c.ID == "chinese" || c.ID == "dangi"
	if num < 1 || num > c.months() || leap && !(lunisolar || c.ID == "hebrew" && num == 5) {
		return 0, rangeErr("Invalid monthCode: %s", code)
	}
	if m := y.ordinal(num, leap); m > 0 {
		return m, nil
	}
	if !constrain {
		return 0, rangeErr("monthCode %s does not exist in this year", code)
	}
	if c.ID == "hebrew" {
		num++
	}
	return y.ordinal(num, false), nil
}

func (c *Calendar) resolveMonth(y year, f Fields, constrain bool) (int, error) {
	if f.Code != nil {
		m, err := c.month(y, *f.Code, constrain)
		if err == nil && f.Month != nil && *f.Month != m {
			err = rangeErr("month and monthCode do not match")
		}
		return m, err
	}
	m := *f.Month
	if m < 1 || m > len(y.months) {
		if !constrain {
			return 0, rangeErr("Invalid month: %d", m)
		}
		m = min(max(m, 1), len(y.months))
	}
	return m, nil
}

func regulateDay(d, n int, constrain bool) (int, error) {
	if d < 1 || d > n {
		if !constrain {
			return 0, rangeErr("Invalid day: %d", d)
		}
		d = min(max(d, 1), n)
	}
	return d, nil
}

func (c *Calendar) resolve(f Fields, day int, constrain bool) (Date, error) {
	y, err := c.resolveYear(f)
	if err != nil {
		return Date{}, err
	}
	info := c.year(y)
	m, err := c.resolveMonth(info, f, constrain)
	if err != nil {
		return Date{}, err
	}
	if day, err = regulateDay(day, info.months[m-1], constrain); err != nil {
		return Date{}, err
	}
	return c.date(y, m, day), nil
}

// DateFrom resolves a date's fields.
func (c *Calendar) DateFrom(f Fields, constrain bool) (Date, error) {
	if err := c.need(f, true, true); err != nil {
		return Date{}, err
	}
	d, err := c.resolve(f, *f.Day, constrain)
	if err == nil {
		err = d.check()
	}
	return d, err
}

// YearMonthFrom resolves a month's fields to its first day.
func (c *Calendar) YearMonthFrom(f Fields, constrain bool) (Date, error) {
	if err := c.need(f, true, false); err != nil {
		return Date{}, err
	}
	d, err := c.resolve(f, 1, constrain)
	if err == nil {
		err = d.CheckMonth()
	}
	return d, err
}

// MonthDayFrom resolves a month and day to a date in a reference year: the
// latest one up to 1972 that has the day, or else the first one after.
func (c *Calendar) MonthDayFrom(f Fields, constrain bool) (Date, error) {
	if err := c.need(f, c != ISO && (f.Code == nil || f.Month != nil), true); err != nil {
		return Date{}, err
	}
	day, code := *f.Day, ""
	if c == ISO {
		y := 1972
		if f.Year != nil {
			if y = *f.Year; y > maxYear || y < -maxYear {
				y = 2000 + y%400 // the leap years repeat
			}
		}
		info := isoYear(y)
		m, err := c.resolveMonth(info, f, constrain)
		if err == nil {
			day, err = regulateDay(day, info.months[m-1], constrain)
		}
		return Date{1972, m, day}, err
	}
	if f.Year != nil || f.Era != nil {
		d, err := c.resolve(f, day, constrain)
		if err == nil {
			err = d.check()
		}
		if err != nil {
			return d, err
		}
		cd := c.Of(d)
		day, code = cd.Day, cd.Code
	} else {
		if _, err := c.month(c.year(1), *f.Code, true); err != nil {
			return Date{}, err
		}
		code = *f.Code
	}
	num, leap, _ := ParseCode(code)
	last := Date{1972, 12, 31}
	top, _ := c.find(last.Days())
	best, bestLen := Date{}, 0
	try := func(y int) (Date, bool) {
		info := c.year(y)
		m := info.ordinal(num, leap)
		if m == 0 {
			return Date{}, false
		}
		n := info.months[m-1]
		d := c.date(y, m, max(min(day, n), 1))
		if y <= top && d.Compare(last) > 0 {
			return d, false
		}
		if n > bestLen {
			best, bestLen = d, n
		}
		return d, day >= 1 && day <= n
	}
	for y := top; y > top-73; y-- {
		if d, ok := try(y); ok {
			return d, nil
		}
	}
	for y := top + 1; y < top+80; y++ {
		if d, ok := try(y); ok {
			return d, nil
		}
	}
	if !constrain {
		return Date{}, rangeErr("Invalid day: %d", day)
	}
	if bestLen == 0 || leap && bestLen < 30 && c.ID != "hebrew" { // no year near has the leap month with this day
		return c.MonthDayFrom(Fields{Code: ptr(fmt.Sprintf("M%02d", num)), Day: &day}, true)
	}
	return best, nil
}

func ptr[T any](v T) *T { return &v }

// balance carries months over into years.
func (c *Calendar) balance(y, m int) (int, int) {
	if c.ID != "hebrew" && c.ID != "chinese" && c.ID != "dangi" {
		n := c.months()
		return y + floorDiv(m-1, n), floorMod(m-1, n) + 1
	}
	for m < 1 {
		y--
		m += len(c.year(y).months)
	}
	for {
		n := len(c.year(y).months)
		if m <= n {
			return y, m
		}
		m -= n
		y++
	}
}

// Add moves a date by years, months, weeks and days in that order.
func (c *Calendar) Add(d Date, u DateDuration, constrain bool) (Date, error) {
	const far = 2*maxDays + 1000
	if u.Years > maxYear || u.Years < -maxYear || u.Months > 13*maxYear || u.Months < -13*maxYear || u.Weeks > far || u.Weeks < -far || u.Days > far || u.Days < -far {
		return Date{}, rangeErr("Date is outside the supported range")
	}
	if u.Years != 0 || u.Months != 0 {
		cd := c.Of(d)
		y := cd.Year + int(u.Years)
		if y > maxYear || y < -maxYear {
			return Date{}, rangeErr("Date is outside the supported range")
		}
		m, err := c.month(c.year(y), cd.Code, constrain)
		if err != nil {
			return Date{}, err
		}
		y, m = c.balance(y, m+int(u.Months))
		day, err := regulateDay(cd.Day, c.year(y).months[m-1], constrain)
		if err != nil {
			return Date{}, err
		}
		d = c.date(y, m, day)
	}
	d = d.AddDays(int(7*u.Weeks + u.Days))
	return d, d.check()
}

// Until is the time from a to b in whole units up to largest.
func (c *Calendar) Until(a, b Date, largest Unit) DateDuration {
	sign := b.Compare(a)
	if sign == 0 {
		return DateDuration{}
	}
	var r DateDuration
	if largest <= Month {
		from, to := c.Of(a), c.Of(b)
		// past reports whether a moved by years and months is beyond b.
		past := func(years, months int) bool {
			y := from.Year + years
			beyond := func(year, month int) bool {
				if year == 0 {
					year = month
				}
				if year == 0 {
					year = cmp(from.Day, to.Day)
				}
				return year*sign > 0
			}
			if months == 0 && beyond(cmp(y, to.Year), strings.Compare(from.Code, to.Code)) {
				return true
			}
			m, _ := c.month(c.year(y), from.Code, true)
			y, m = c.balance(y, m+months)
			return beyond(cmp(y, to.Year), cmp(m, to.Month))
		}
		years, months := 0, 0
		if largest == Year {
			years = to.Year - from.Year
			for years*sign > 0 && past(years, 0) {
				years -= sign
			}
		} else {
			months = (to.Year-from.Year)*c.months() + to.Month - from.Month
			if months -= 2 * sign; months*sign < 0 {
				months = 0
			}
		}
		for !past(years, months+sign) {
			months += sign
		}
		r.Years, r.Months = int64(years), int64(months)
		a, _ = c.Add(a, r, true)
	}
	n := b.Days() - a.Days()
	if largest == Week {
		r.Weeks = int64(n / 7)
		n %= 7
	}
	r.Days = int64(n)
	return r
}

package temporal

import (
	"math/big"
	"testing"
	"time"
)

func date(t *testing.T, s string) Date {
	t.Helper()
	p, err := ParseDateTime(s)
	if err != nil {
		t.Fatal(err)
	}
	return p.Date
}

func TestDaysMatchGo(t *testing.T) {
	for n := -maxDays; n <= maxDays; n += 9973 {
		d := DateOf(n)
		if d.Days() != n || !d.valid() {
			t.Fatalf("DateOf(%d) = %v, back to %d", n, d, d.Days())
		}
		g := time.Unix(int64(n)*86400, 0).UTC()
		if g.Year() != d.Year || int(g.Month()) != d.Month || g.Day() != d.Day {
			t.Fatalf("day %d = %v, want %v", n, d, g)
		}
		wd, y, w := d.Weekday(), 0, 0
		y, w = d.Week()
		gy, gw := g.ISOWeek()
		if wd%7 != int(g.Weekday()) || d.YearDay() != g.YearDay() || y != gy || w != gw {
			t.Fatalf("%v: weekday %d, week %d-%d; want %v, %d-%d", d, wd, y, w, g.Weekday(), gy, gw)
		}
	}
}

// Dates in each calendar with their known ISO dates.
func TestCalendars(t *testing.T) {
	for _, x := range []struct {
		cal, iso string
		era      string
		ey, y    int
		code     string
		day      int
	}{
		{"gregory", "2024-02-29", "ce", 2024, 2024, "M02", 29},
		{"gregory", "0000-01-01", "bce", 1, 0, "M01", 1},
		{"buddhist", "2024-01-01", "be", 2567, 2567, "M01", 1},
		{"roc", "2024-01-01", "roc", 113, 113, "M01", 1},
		{"roc", "1911-12-31", "broc", 1, 0, "M12", 31},
		{"japanese", "2019-05-01", "reiwa", 1, 2019, "M05", 1},
		{"japanese", "2019-04-30", "heisei", 31, 2019, "M04", 30},
		{"japanese", "1873-01-01", "meiji", 6, 1873, "M01", 1},
		{"japanese", "1872-12-31", "ce", 1872, 1872, "M12", 31},
		{"coptic", "2023-09-12", "am", 1740, 1740, "M01", 1},
		{"ethiopic", "2023-09-12", "am", 2016, 2016, "M01", 1},
		{"ethioaa", "2023-09-12", "aa", 7516, 7516, "M01", 1},
		{"hebrew", "2023-09-16", "am", 5784, 5784, "M01", 1},
		{"hebrew", "2024-02-10", "am", 5784, 5784, "M05L", 1},
		{"hebrew", "2024-04-23", "am", 5784, 5784, "M07", 15},
		{"indian", "2024-03-21", "shaka", 1946, 1946, "M01", 1},
		{"persian", "2024-03-20", "ap", 1403, 1403, "M01", 1},
		{"persian", "2025-03-20", "ap", 1403, 1403, "M12", 30},
		{"islamic-umalqura", "2024-03-11", "ah", 1445, 1445, "M09", 1},
		{"islamic-civil", "2023-07-19", "ah", 1445, 1445, "M01", 1},
		{"islamic-tbla", "2023-07-18", "ah", 1445, 1445, "M01", 1},
		{"chinese", "2024-02-10", "", 0, 2024, "M01", 1},
		{"chinese", "2023-03-22", "", 0, 2023, "M02L", 1},
		{"chinese", "1900-01-31", "", 0, 1900, "M01", 1},
		{"dangi", "2024-02-10", "", 0, 2024, "M01", 1},
	} {
		c, err := CalendarByID(x.cal)
		if err != nil {
			t.Fatal(err)
		}
		g := c.Of(date(t, x.iso))
		if g.Era != x.era || g.EraYear != x.ey || g.Year != x.y || g.Code != x.code || g.Day != x.day {
			t.Errorf("%s %s = %+v, want %+v", x.cal, x.iso, g, x)
		}
	}
}

// Every calendar converts every date both ways, and Until undoes Add.
func TestCalendarRoundTrips(t *testing.T) {
	for _, id := range Calendars() {
		c := calendars[id]
		last := -10000
		for n := -800000; n < 200000; n += 97 {
			d := DateOf(n)
			g := c.Of(d)
			if back := c.date(g.Year, g.Month, g.Day); back != d {
				t.Fatalf("%s: %v = %+v, back to %v", id, d, g, back)
			}
			if g.Year < last || g.Day > g.DaysInMonth || g.YearDay > g.DaysInYear || g.DaysInMonth < 5 || g.DaysInMonth > 31 {
				t.Fatalf("%s: %v = %+v", id, d, g)
			}
			last = g.Year
			if r, err := c.DateFrom(Fields{Year: &g.Year, Code: &g.Code, Day: &g.Day}, false); err != nil || r != d {
				t.Fatalf("%s: from %+v = %v, %v", id, g, r, err)
			}
			for _, k := range []int{1, 40, 500, 5000, -1, -40, -500, -5000} {
				e := d.AddDays(k)
				for u := Year; u <= Day; u++ {
					u2 := c.Until(d, e, u)
					if r, err := c.Add(d, u2, true); err != nil || r != e {
						t.Fatalf("%s: %v to %v by %v = %+v, which leads to %v, %v", id, d, e, u, u2, r, err)
					}
				}
			}
		}
	}
}

func TestMonthDays(t *testing.T) {
	for _, x := range []struct {
		cal, code string
		day       int
		iso       string
	}{
		{"iso8601", "M02", 29, "1972-02-29"}, {"gregory", "M02", 29, "1972-02-29"},
		{"hebrew", "M05L", 1, "1970-02-07"}, {"hebrew", "M04", 26, "1972-12-31"}, {"hebrew", "M04", 27, "1972-01-14"},
		{"chinese", "M01", 1, "1972-02-15"}, {"coptic", "M13", 6, "1971-09-11"},
	} {
		c := calendars[x.cal]
		if d, err := c.MonthDayFrom(Fields{Code: &x.code, Day: &x.day}, false); err != nil || d.String() != x.iso {
			t.Errorf("%s %s-%d = %v, %v; want %s", x.cal, x.code, x.day, d, err, x.iso)
		}
	}
}

func TestDurations(t *testing.T) {
	for in, want := range map[string]string{
		"P1Y2M3W4DT5H6M7.008009001S": "P1Y2M3W4DT5H6M7.008009001S", "-PT0.5H": "-PT30M", "PT1.25M": "PT1M15S",
		"P0D": "PT0S", "PT0.000000001S": "PT0.000000001S", "p1dt1h": "P1DT1H", "PT1000S": "PT1000S",
		"PT0.999999999H": "PT59M59.9999964S",
	} {
		if d, err := ParseDuration(in); err != nil || d.Format(-1) != want {
			t.Errorf("%s = %s, %v; want %s", in, d.Format(-1), err, want)
		}
	}
	for _, s := range []string{"", "P", "PT", "P1", "PT1", "P1.5D", "PT1.5H1M", "P1M1Y", "PT1.1234567891S", "1D", "P1Y1Y", "P4294967296Y", "P1DT"} {
		if d, err := ParseDuration(s); err == nil {
			t.Errorf("%q = %v, want an error", s, d)
		}
	}
	d := func(s string) Duration {
		d, err := ParseDuration(s)
		if err != nil {
			t.Fatal(s, err)
		}
		return d
	}
	ny, _ := ZoneByID("america/new_york")
	at := func(s string) *big.Int {
		p, err := ParseDateTime(s)
		if err != nil {
			t.Fatal(err)
		}
		n, err := ny.Instant(DateTime{p.Date, *p.Time}, "compatible")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	plain := &Relative{Cal: ISO, Date: Date{2020, 1, 1}}
	spring := &Relative{Cal: ISO, Date: Date{2024, 3, 9}, Zone: ny, Ns: at("2024-03-09T12:00")}
	for _, x := range []struct {
		d    string
		o    Rounding
		rel  *Relative
		want string
	}{
		{"PT130M", Rounding{Hour, Nanosecond, 1, "halfExpand"}, nil, "PT2H10M"},
		{"PT2H30M", Rounding{Hour, Hour, 1, "halfExpand"}, nil, "PT3H"},
		{"P50DT50H50M50.5S", Rounding{Year, Second, 1, "halfExpand"}, plain, "P1M21DT2H50M51S"},
		{"P1Y11M24D", Rounding{Year, Year, 1, "halfExpand"}, plain, "P2Y"},
		{"P1Y11M31D", Rounding{Year, Month, 1, "trunc"}, plain, "P2Y"},
		{"-P1Y11M24D", Rounding{Year, Month, 1, "ceil"}, plain, "-P1Y11M"},
		{"PT24H", Rounding{Day, Nanosecond, 1, "halfExpand"}, spring, "P1DT1H"},
		{"P1D", Rounding{Hour, Nanosecond, 1, "halfExpand"}, spring, "PT23H"},
	} {
		if r, err := d(x.d).Round(x.o, x.rel); err != nil || r.Format(-1) != x.want {
			t.Errorf("round %s %+v = %s, %v; want %s", x.d, x.o, r.Format(-1), err, x.want)
		}
	}
	for _, x := range []struct {
		d    string
		u    Unit
		rel  *Relative
		want float64
	}{
		{"PT2756H", Month, plain, 3.7944444444444443}, {"P1D", Hour, spring, 23}, {"PT90M", Hour, nil, 1.5}, {"P1Y", Day, plain, 366},
	} {
		if v, err := d(x.d).Total(x.u, x.rel); err != nil || v != x.want {
			t.Errorf("total %s in %v = %v, %v; want %v", x.d, x.u, v, err, x.want)
		}
	}
}

func TestZones(t *testing.T) {
	ny, err := ZoneByID("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ local, how, want string }{
		{"2024-03-10T02:30", "compatible", "2024-03-10T03:30:00"}, {"2024-03-10T02:30", "earlier", "2024-03-10T01:30:00"},
		{"2024-03-10T02:30", "later", "2024-03-10T03:30:00"}, {"2024-03-10T02:30", "reject", ""},
		{"2024-11-03T01:30", "reject", ""}, {"2024-06-01T12:00", "reject", "2024-06-01T12:00:00"},
	} {
		p, _ := ParseDateTime(x.local)
		n, err := ny.Instant(DateTime{p.Date, *p.Time}, x.how)
		got := ""
		if err == nil {
			dt := ny.Local(n)
			got = dt.Date.String() + "T" + dt.Time.Format(-1)
		}
		if got != x.want {
			t.Errorf("%s %s = %q, want %q", x.local, x.how, got, x.want)
		}
	}
	n := big.NewInt(1710000000 * nsSecond) // 2024-03-09
	if g := ny.Transition(n, true); g == nil || g.Int64() != 1710054000*nsSecond {
		t.Errorf("next change = %v", g)
	}
	if g := ny.Transition(n, false); g == nil || g.Int64() != 1699164000*nsSecond {
		t.Errorf("last change = %v", g)
	}
	a, _ := ZoneByID("asia/calcutta")
	b, _ := ZoneByID("Asia/Kolkata")
	if a.ID != "Asia/Calcutta" || !a.Equal(b) || a.Equal(ny) {
		t.Errorf("%s and %s", a.ID, b.ID)
	}
	// Midnight is skipped in São Paulo when its summer time began.
	sp, _ := ZoneByID("America/Sao_Paulo")
	if s, err := sp.StartOfDay(Date{2018, 11, 4}); err != nil || sp.Local(s).Time.Hour != 1 {
		t.Errorf("start of day = %v, %v", s, err)
	}
	for name := range zones() {
		if _, err := ZoneByID(name); err != nil {
			t.Error(err)
		}
	}
}

func TestParse(t *testing.T) {
	for _, s := range []string{"2024-01-01", "20240101", "+002024-01-01T10", "2024-01-01T10:20:30.123456789Z", "2024-01-01 10:20:60", "2024-01-01T1020+0530[Asia/Kolkata][u-ca=hebrew]", "2024-01-01[!u-ca=iso8601][x-y=a-b]"} {
		if _, err := ParseDateTime(s); err != nil {
			t.Error(err)
		}
	}
	for _, s := range []string{"", "2024-1-1", "2024-0101", "202401-01", "-000000-01-01", "2024-02-30", "2024-01-01T", "2024-01-01T24:00", "2024-01-01T10:2030", "2024-01-01T10:20:30.1234567890", "2024-01-01[!foo=bar]", "2024-01-01[u-ca=a][!u-ca=b]", "2024-01-01[u-ca=iso8601][UTC]", "2024-01-01Z", "2024-01-01x"} {
		if p, err := ParseDateTime(s); err == nil {
			t.Errorf("%q = %+v, want an error", s, p)
		}
	}
	for s, ok := range map[string]bool{"12:30": true, "1230": false, "T1230": true, "1330": true, "2021-12": false, "202112": false, "T202112": true, "12-14": false, "2024-01-01T10:00": true, "2024-01-01": false, "10:00Z": false, "10:00[UTC]": true} {
		if _, err := ParseTime(s); (err == nil) != ok {
			t.Errorf("ParseTime(%q): %v", s, err)
		}
	}
}

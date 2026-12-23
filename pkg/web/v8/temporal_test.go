package v8

import (
	"context"
	"testing"
)

func TestTemporal(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	for _, c := range [][2]string{
		{`T.PlainDate.from('2024-02-29').add({years:1})`, "2025-02-28"},
		{`T.PlainDate.from({year:2024,month:2,day:30})`, "2024-02-29"},
		{`T.PlainDate.from({year:2024,month:2,day:30},{overflow:'reject'})`, "RangeError"},
		{`T.PlainDate.from('2020-01-01').until('2024-03-15',{largestUnit:'years'})`, "P4Y2M14D"},
		{`T.PlainDate.from('2020-01-01').since('2024-03-15',{largestUnit:'months'})`, "-P50M14D"},
		{`(d=>[d.year,d.monthCode,d.day,d.era,d.inLeapYear])(new T.PlainDate(2024,12,25,'hebrew'))`, "5785,M03,24,am,false"},
		{`T.PlainDate.from({calendar:'japanese',era:'reiwa',eraYear:6,month:5,day:1})`, "2024-05-01[u-ca=japanese]"},
		{`T.PlainDate.from('2024-12-25').toZonedDateTime({timeZone:'America/New_York',plainTime:'10:30'})`, "2024-12-25T10:30:00-05:00[America/New_York]"},
		{`T.ZonedDateTime.from('2024-03-10T02:30[America/New_York]')`, "2024-03-10T03:30:00-04:00[America/New_York]"},
		{`T.ZonedDateTime.from('2024-03-10T00:00[America/New_York]').hoursInDay`, "23"},
		{`T.ZonedDateTime.from('2024-03-10T00:00[America/New_York]').add({hours:24})`, "2024-03-11T01:00:00-04:00[America/New_York]"},
		{`T.ZonedDateTime.from('2024-03-10T00:00[America/New_York]').add({days:1})`, "2024-03-11T00:00:00-04:00[America/New_York]"},
		{`T.ZonedDateTime.from('2024-06-10T00:00[America/New_York]').getTimeZoneTransition('next')`, "2024-11-03T01:00:00-05:00[America/New_York]"},
		{`T.ZonedDateTime.from('2024-06-10T13:45:10[America/New_York]').round('hour')`, "2024-06-10T14:00:00-04:00[America/New_York]"},
		{`T.ZonedDateTime.from('2024-06-10T13:45:10[America/New_York]').toLocaleString()`, "6/10/2024, 1:45:10 PM EDT"},
		{`T.Instant.from('2024-06-10T13:45:10.123456789Z').toString({smallestUnit:'millisecond'})`, "2024-06-10T13:45:10.123Z"},
		{`T.Instant.from('2024-06-10T13:45:10+02:00').epochNanoseconds`, "1718019910000000000"},
		{`T.Instant.fromEpochMilliseconds(-1)`, "1969-12-31T23:59:59.999Z"},
		{`T.Instant.from('2024-06-10T00:00Z').until('2024-06-12T01:01Z',{largestUnit:'hours'})`, "PT49H1M"},
		{`T.PlainTime.from('10:20').add({minutes:1000})`, "03:00:00"},
		{`T.PlainTime.from('10:20:30').round({smallestUnit:'minute',roundingIncrement:15})`, "10:15:00"},
		{`T.PlainYearMonth.from('2024-01').add({months:13})`, "2025-02"},
		{`T.PlainMonthDay.from('02-29').toPlainDate({year:2023})`, "2023-02-28"},
		{`T.PlainMonthDay.from({monthCode:'M02',day:29}).toString({calendarName:'always'})`, "1972-02-29[u-ca=iso8601]"},
		{`T.Duration.from({minutes:130}).round({largestUnit:'hours'})`, "PT2H10M"},
		{`T.Duration.from({days:45}).total({unit:'months',relativeTo:'2024-01-01'})`, "1.4827586206896552"},
		{`T.Duration.from({months:1}).total('days')`, "RangeError"},
		{`T.Duration.compare({hours:25},{days:1})`, "1"},
		{`JSON.stringify([T.PlainDate.from('2024-01-02'),T.Duration.from({hours:1})])`, `["2024-01-02","PT1H"]`},
		{`T.PlainDate.from('2024-01-02') < 1`, "TypeError"},
		{`T.PlainDate(1,1,1)`, "TypeError"},
		{`T.PlainDate.prototype.add.call({})`, "TypeError"},
		{`new Intl.DateTimeFormat('en',{dateStyle:'full'}).format(T.PlainDate.from('2024-01-02'))`, "Tuesday, January 2, 2024"},
		{`new Intl.DateTimeFormat('en',{timeStyle:'short'}).format(T.PlainDate.from('2024-01-02'))`, "TypeError"},
		{`T.PlainTime.from('13:02').toLocaleString()`, "1:02:00 PM"},
		{`T.PlainDate.from("2000-12-01").until("2001-01-01", {largestUnit: "months"})`, "P1M"},
		{`T.PlainDate.from("2012-01-01").until("2012-02-01", {largestUnit: "months", smallestUnit: "weeks", roundingMode: "ceil"})`, "P1M"},
		{`T.PlainDate.from("-271821-04-19").until("+275760-09-13", {smallestUnit: "day", roundingIncrement: 2})`, "P200000000D"},
		{`new Date(0).toTemporalInstant()`, "1970-01-01T00:00:00Z"},
		{`new (class D extends T.PlainDate {})(2024,1,1).constructor.name`, "D"},
	} {
		v, err := iso.Eval(context.Background(), `(T => { try { return String(`+c[0]+`) } catch (e) { return e.name } })(Temporal)`)
		if err != nil {
			t.Fatal(c[0], err)
		}
		if v.Str() != c[1] {
			t.Errorf("%s = %q, want %q", c[0], v.Str(), c[1])
		}
	}
}

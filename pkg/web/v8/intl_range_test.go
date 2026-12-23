package v8

import (
	"context"
	"testing"
)

func TestDateRanges(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	const pre = `var A=Date.UTC(2007,0,10,10,5), B=Date.UTC(2007,0,20,11,30), C=Date.UTC(2007,0,10,10,45), D=Date.UTC(2007,0,10,15,45);
var r=(l,o,x,y)=>new Intl.DateTimeFormat(l,{timeZone:"UTC",...o}).formatRange(x,y);
var m={year:"numeric",month:"short",day:"numeric"}, hm={hour:"numeric",minute:"numeric"};`
	if _, err := iso.Eval(context.Background(), pre); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`r("en",m,A,B)`:                       "Jan 10 – 20, 2007",
		`r("en",m,A,D)`:                       "Jan 10, 2007",
		`r("en",hm,A,C)`:                      "10:05 – 10:45 AM",
		`r("en",hm,A,D)`:                      "10:05 AM – 3:45 PM",
		`r("en",{...m,...hm},A,D)`:            "Jan 10, 2007, 10:05 AM – 3:45 PM",
		`r("en",hm,A,B)`:                      "1/10/2007, 10:05 AM – 1/20/2007, 11:30 AM",
		`r("de",m,A,B)`:                       "10.–20. Jan. 2007",
		`r("fr",m,A,B)`:                       "10–20 janv. 2007",
		`r("ko",m,A,B)`:                       "2007년 1월 10일 ~ 20일",
		`r("en",{...hm,hourCycle:"h23"},A,D)`: "10:05 – 15:45",
		`new Intl.DateTimeFormat("en",{timeZone:"UTC",month:"short",day:"numeric",hour:"numeric"}).formatRangeToParts(D,D+6*36e5).map(p=>p.value+":"+p.source).join("|")`: "Jan:shared| :shared|10:shared|, :shared|3:startRange| – :shared|9:endRange| :shared|PM:shared",
	} {
		v, err := iso.Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if v.Str() != want {
			t.Errorf("%s = %q, want %q", src, v.Str(), want)
		}
	}
}

func TestDurationFormat(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	for src, want := range map[string]string{
		`new Intl.DurationFormat("en",{style:"long"}).format({hours:1,minutes:2})`:                                     "1 hour, 2 minutes",
		`new Intl.DurationFormat("en").format({days:-1,hours:-2})`:                                                     "-1 day, 2 hr",
		`new Intl.DurationFormat("de",{style:"digital"}).format({days:4,hours:5,minutes:6,seconds:7,milliseconds:80})`: "4 Tg., 5:06:07,08",
		`new Intl.DurationFormat("en",{style:"digital",fractionalDigits:2}).format({seconds:-2,milliseconds:-999})`:    "-0:00:02.99",
		`new Intl.DurationFormat("en",{style:"narrow"}).formatToParts({hours:1}).map(p=>p.type+p.value+p.unit).join()`: "integer1hour,unithhour",
		`Temporal.Duration.from("PT1H2M").toLocaleString("de",{style:"long"})`:                                         "1 Stunde, 2 Minuten",
		`try{new Intl.DurationFormat("en",{hours:"numeric",minutes:"long"})}catch(e){e.name}`:                          "RangeError",
	} {
		v, err := iso.Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if v.Str() != want {
			t.Errorf("%s = %q, want %q", src, v.Str(), want)
		}
	}
}

func TestWordBreaks(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	for src, want := range map[string]string{
		`[...new Intl.Segmenter("ja",{granularity:"word"}).segment("東京都に住んでいる。OK go")].map(x=>x.segment+(x.isWordLike?"":"_")).join("|")`:                                               "東京|都|に|住|んで|いる|。_|OK| _|go",
		`[...new Intl.Segmenter("th",{granularity:"word"}).segment("ภาษาไทยง่ายมาก 5")].map(x=>x.segment).join("|")`:                                                                    "ภาษา|ไทย|ง่าย|มาก| |5",
		`{let b=Intl.v8BreakIterator("en"),s="It is 42",l=[],p;b.adoptText(s);b.first();while((p=b.next())!=-1)l.push(p+b.breakType());l.join()}`:                                       "2letter,3none,5letter,6none,8number",
		`{let b=new Intl.v8BreakIterator("en",{type:"line"}),s="Well-known (big) 日本、語",l=[],a=b.first(),p;b.adoptText(s);while((p=b.next())!=-1){l.push(s.slice(a,p));a=p}l.join("|")}`: "Well-|known |(big) |日|本、|語",
	} {
		v, err := iso.Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if v.Str() != want {
			t.Errorf("%s = %q, want %q", src, v.Str(), want)
		}
	}
}

func TestZoneNames(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	const pre = `var z=(l,timeZone,timeZoneName,m)=>new Intl.DateTimeFormat(l,{timeZone,timeZoneName}).formatToParts(Date.UTC(2026,m,15,12)).find(p=>p.type=="timeZoneName").value`
	if _, err := iso.Eval(context.Background(), pre); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`z("en","America/New_York","short",0)`:         "EST",
		`z("en","America/New_York","shortGeneric",6)`:  "ET",
		`z("en","America/Phoenix","longGeneric",6)`:    "Mountain Standard Time",
		`z("de","Europe/Berlin","long",6)`:             "Mitteleuropäische Sommerzeit",
		`z("fr","America/Los_Angeles","longOffset",0)`: "UTC−08:00",
		`z("en","Europe/Dublin","long",6)`:             "Irish Standard Time",
		`z("en","Europe/Dublin","shortGeneric",6)`:     "Ireland Time",
		`z("ar-EG","Africa/Cairo","short",0)`:          "غرينتش+٢",
		`z("en","+05:30","long",0)`:                    "GMT+05:30",
		`z("en","UTC","long",0)`:                       "Coordinated Universal Time",
		`z("en","Canada/Yukon","short",0)`:             "GMT-7",
	} {
		v, err := iso.Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if v.Str() != want {
			t.Errorf("%s = %q, want %q", src, v.Str(), want)
		}
	}
}

func TestCalendarDates(t *testing.T) {
	iso := NewIsolate(DefaultTierConfig())
	const pre = `var f=(l,calendar,o,y,m,d)=>new Date(Date.UTC(y,m-1,d)).toLocaleDateString(l,{timeZone:"UTC",calendar,...o})`
	if _, err := iso.Eval(context.Background(), pre); err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`f("ja","japanese",{dateStyle:"long"},2019,5,23)`:                                                            "令和元年5月23日",
		`f("ja","japanese",{},2019,4,30)`:                                                                            "H31/4/30",
		`f("zh","chinese",{dateStyle:"full"},2020,5,23)`:                                                             "2020庚子年闰四月初一星期六",
		`f("zh","chinese",{},2020,5,23)`:                                                                             "2020年闰四月1",
		`f("en","hebrew",{dateStyle:"long"},2024,3,11)`:                                                              "1 Adar II 5784",
		`f("en","hebrew",{dateStyle:"long"},2024,2,10)`:                                                              "1 Adar I 5784",
		`f("en","hebrew",{dateStyle:"long"},2025,3,1)`:                                                               "1 Adar 5785",
		`f("en","buddhist",{dateStyle:"full"},2026,12,23)`:                                                           "Wednesday, December 23, 2569 BE",
		`f("en","ethiopic",{dateStyle:"long"},2026,9,11)`:                                                            "Meskerem 1, 2019 AM",
		`f("th",undefined,{},2026,2,1)`:                                                                              "1/2/2569",
		`new Intl.DateTimeFormat("fa").resolvedOptions().calendar`:                                                   "persian",
		`new Intl.DateTimeFormat("en-u-ca-islamic").resolvedOptions().calendar`:                                      "islamic-tbla",
		`new Intl.DateTimeFormat("en-u-ca-roc",{calendar:"dangi"}).resolvedOptions().locale`:                         "en",
		`Temporal.PlainDate.from("2024-05-01[u-ca=japanese]").toLocaleString("en-u-ca-japanese",{dateStyle:"long"})`: "May 1, 6 Reiwa",
	} {
		v, err := iso.Eval(context.Background(), src)
		if err != nil {
			t.Errorf("%s: %v", src, err)
		} else if v.Str() != want {
			t.Errorf("%s = %q, want %q", src, v.Str(), want)
		}
	}
}

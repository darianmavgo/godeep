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

package devtools

import (
	"encoding/json"
	"testing"
)

// Of an object that is given by value only the properties that are its own for certain
// are read: a Proxy, a dataset and a Storage have numbered ones at most. The answers are
// those of Chromium 162.
func TestProxyByValue(t *testing.T) {
	p := newProbe(t, `<i id=zi data-q=1><b></b></i>`)
	for x, want := range map[string]string{
		`new Proxy({a:1},{})`:           `{}`,
		`new Proxy({a:1, 0:2, 7:3},{})`: `{"0":2,"7":3}`,
		`new Proxy([1,2],{})`:           `{"0":1,"1":2}`,
		`new Proxy({},{ownKeys(){return ['a','5']}, getOwnPropertyDescriptor(){return {value:4,enumerable:true,configurable:true}}, get(){return 9}})`: `{"5":9}`,
		`({x: new Proxy({a:1},{})})`: `{"x":{}}`,
		`zi.dataset`:                 `{}`,
		`zi.children`:                `{"0":{}}`,
		`zi.attributes`:              `{"0":{},"1":{}}`,
		`sessionStorage.setItem("k", "v"), sessionStorage`: `{}`,
		`({get g(){return 3}, 3: 1})`:                      `{"3":1,"g":3}`,
	} {
		v := p.call("Runtime.evaluate", `{"returnByValue":true,"expression":`+quoted(x)+`}`)
		if got, _ := json.Marshal(at(v, "result.value")); string(got) != want {
			t.Errorf("%s: %s, want %s", x, got, want)
		}
	}
}

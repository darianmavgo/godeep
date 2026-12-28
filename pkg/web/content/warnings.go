package content

import (
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
)

// What the developer tools warn of when somebody wants to know (blink's performance_monitor.cc,
// and Log.startViolationsReport of the protocol).

// The kinds of warnings that Gomium has, by the names of Log.ViolationSetting.
const (
	WarnDiscouraged = "discouragedAPIUse"
	WarnBlocked     = "blockedEvent"
	WarnHandler     = "handler"
	WarnRecurring   = "recurringHandler"
)

type warned struct {
	over map[string]float64 // milliseconds, by kind
	fn   func(ConsoleEntry)
}

// WarnOf has fn told, on the goroutine of p, of what took longer than over says for its kind,
// in milliseconds. A call that is discouraged takes none, so that it needs less than that.
// key is whose wish it is; without fn it has none any more.
func (p *Page) WarnOf(key any, over map[string]float64, fn func(ConsoleEntry)) {
	if fn == nil {
		if _, ok := p.warns[key]; !ok {
			return
		}
		delete(p.warns, key)
	} else {
		if p.warns == nil {
			p.warns = map[any]warned{}
		}
		p.warns[key] = warned{over, fn}
	}
	p.setWarns()
}

// setWarns tells the scripts what is wanted: the least for each kind, 0 for nothing.
func (p *Page) setWarns() {
	if p.Runtime == nil {
		return
	}
	least := map[string]float64{}
	for _, w := range p.warns {
		for kind, ms := range w.over {
			if had := least[kind]; ms != 0 && (had == 0 || ms < had) {
				least[kind] = ms
			}
		}
	}
	_, _ = p.Runtime.Call("__warns", least[WarnDiscouraged], least[WarnBlocked], least[WarnHandler], least[WarnRecurring])
}

// warn is js.Runtime.Warned.
func (p *Page) warn(w js.Warning) {
	e := ConsoleEntry{Source: FromViolation, Level: "debug", Text: w.Text}
	if w.At != (v8.Place{}) {
		e.URL, e.Line = w.At.Script, w.At.Line
	} else {
		e.Here, e.Led = p.Runtime.Here()
	}
	for _, to := range p.warns {
		if over, ok := to.over[w.Kind]; ok && over < w.MS {
			to.fn(e)
		}
	}
}

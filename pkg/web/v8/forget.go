package v8

import (
	"time"

	"godeep/pkg/web/v8/ignition"
)

// The syntax trees of functions that nobody has called are dropped once their
// script has had this long to start up.
const (
	forgetAfter = 2 * time.Second
	forgetMin   = 4 << 10 // smaller scripts are not worth it
)

type started struct {
	code []*ignition.BytecodeArray
	at   time.Time
}

// remember has the unused trees of a script of n bytes dropped later.
func (iso *Isolate) remember(n int, code ...*ignition.BytecodeArray) {
	if n >= forgetMin {
		iso.started = append(iso.started, started{code, time.Now()})
	}
}

// forgetUnused runs between calls from the host.
func (iso *Isolate) forgetUnused() {
	for len(iso.started) > 0 && time.Since(iso.started[0].at) > forgetAfter {
		for _, ba := range iso.started[0].code {
			ba.Forget()
		}
		iso.started[0] = started{}
		iso.started = iso.started[1:]
	}
}

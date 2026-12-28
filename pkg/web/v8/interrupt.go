package v8

import (
	"math/bits"

	"godeep/pkg/web/v8/ignition"
)

// Terminated is the error of a script that was ended from outside.
var Terminated = ignition.Terminated

// Ask is one bit of the word that a running script looks at now and then: once in 256
// calls, and in loops. Each asker has one of its own.
type Ask uint32

const (
	AskEnd      Ask = 1 << iota // end the script: Terminate
	AskCommands                 // developer tools have something that can't wait
	AskPause                    // stop at the next statement
	AskSample                   // where is it? For a profile
	AskSlow                     // wait, as on a slower processor
	AskHeap                     // what has it allocated?
)

// OnAsk has fn called, on the script's goroutine, when the script looks and a has been
// asked for since. An error of fn ends the script. nil ends that.
func (iso *Isolate) OnAsk(a Ask, fn func(Ctx) error) {
	if iso.onAsk == nil {
		iso.onAsk = map[Ask]func(Ctx) error{}
	}
	iso.onAsk[a] = fn
}

// Ask asks for a, from any goroutine.
func (iso *Isolate) Ask(a Ask) { iso.asks.Or(uint32(a)) }

// Unask takes that back.
func (iso *Isolate) Unask(a Ask) { iso.asks.And(^uint32(a)) }

// Check is what scripts look with.
func (iso *Isolate) Check(ctx Ctx) error {
	if iso.asks.Load() != 0 {
		if err := iso.asked(ctx); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (iso *Isolate) asked(ctx Ctx) error {
	for w := iso.asks.Swap(0); w != 0; w &= w - 1 {
		a := Ask(1) << bits.TrailingZeros32(w)
		if a == AskEnd {
			if ba := codeOf(iso.top); iso.ending != nil && (ba == nil && !iso.inWasm() || ba != nil && ba.Internal()) {
				defer iso.Ask(AskEnd) // not the host's own code
				continue
			}
			iso.asks.Or(w & (w - 1))
			return Terminated
		}
		if fn := iso.onAsk[a]; fn != nil {
			if err := fn(ctx); err != nil {
				iso.asks.Or(w & (w - 1))
				return err
			}
		}
	}
	return nil
}

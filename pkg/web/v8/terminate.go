package v8

import "godeep/pkg/web/v8/ignition"

// Terminate has the script that runs, or the next one, end at once, which it can't catch,
// with its microtasks. ended is called when it has; then scripts run again. It reports
// whether nobody has asked for that already. Code of the host's own is let through.
func (iso *Isolate) Terminate(ended func()) bool {
	if iso.ending != nil {
		return false
	}
	iso.ending = ended
	iso.Ask(AskEnd)
	iso.listen()
	return true
}

// listen has Enter call hears while somebody wants to know of calls.
func (iso *Isolate) listen() { iso.entered = iso.dbg != nil || iso.ending != nil || iso.given != nil }

func (iso *Isolate) hears(c *ignition.CallInfo) error {
	if iso.ending != nil {
		if err := iso.ends(); err != nil {
			iso.Leave(c)
			return err
		}
	}
	if iso.dbg != nil {
		iso.dbg.enter(c)
	}
	if iso.given != nil {
		iso.given.look(true)
	}
	return nil
}

// Terminating reports whether Terminate still waits for a script.
func (iso *Isolate) Terminating() bool { return iso.ending != nil }

// ends is asked by a function that begins, or a loop: whether it ends for Terminate.
func (iso *Isolate) ends() error {
	if iso.asks.Load()&uint32(AskEnd) == 0 {
		return nil
	}
	if ba := codeOf(iso.top); ba == nil || ba.Internal() {
		return nil
	}
	iso.Unask(AskEnd)
	return Terminated
}

// Ended tells who called Terminate that a script has ended for it, if one has.
func (iso *Isolate) Ended() {
	if iso.ending == nil || iso.asks.Load()&uint32(AskEnd) != 0 {
		return
	}
	ended := iso.ending
	iso.ending = nil
	iso.listen()
	ended()
}

// dropped reports whether the microtasks have gone with a script that has ended for
// Terminate.
func (iso *Isolate) dropped() bool {
	if iso.ending == nil || iso.asks.Load()&uint32(AskEnd) != 0 {
		return false
	}
	iso.microtasks = iso.microtasks[:0]
	iso.Ended()
	return true
}

// Spare takes back what Terminate asked for.
func (iso *Isolate) Spare() {
	if iso.ending != nil {
		iso.ending = nil
		iso.listen()
		iso.Unask(AskEnd)
	}
}

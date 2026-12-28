package devtools

import (
	"sync"
	"time"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/js"
)

// virtualTime is the clock that the client steers (Chromium's
// InspectorEmulationAgent::setVirtualTimePolicy).
type virtualTime struct {
	clock *js.Steering
	base  time.Time // where it began
	deaf  func()

	mu   sync.Mutex
	open map[string]func() // requests, by their IDs
}

// ticksFrom is what the ticks of a browser count from: when this program began, less a
// day, since they are never 0.
var ticksFrom = time.Now().Add(-24 * time.Hour)

func (e *emulation) virtualTime(c *Call) (any, error) {
	var a struct {
		Policy string   `json:"policy"`
		Budget *float64 `json:"budget"`
		Most   *int     `json:"maxVirtualTimeTaskStarvationCount"`
		Date   *float64 `json:"initialVirtualTime"`
	}
	if err := need(c, "policy"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	budget, most := 0.0, 0
	if a.Budget != nil {
		budget = *a.Budget
	}
	if a.Most != nil {
		most = *a.Most
	}
	goes := a.Policy == "advance" || a.Policy == "pauseIfNetworkFetchesPending"
	switch {
	case budget < 0:
		return nil, invalid("budget must be non-negative")
	case !goes && a.Budget != nil:
		return nil, invalid("Can only specify budget for non-Pause policy")
	case !goes && a.Most != nil:
		return nil, invalid("Can only specify starvation count for non-Pause policy")
	}
	v := &e.time
	if v.clock == nil {
		date := time.Time{}
		if a.Date != nil {
			date = time.UnixMicro(int64(*a.Date * 1e6))
		}
		v.clock = js.NewSteering(date)
		v.base = v.clock.Now()
		v.open = map[string]func(){}
		v.deaf = e.s.target.Watch().Listen(v.step)
		e.now.Time = v.clock
		e.apply()
	}
	if goes {
		v.clock.Go(time.Duration(budget*float64(time.Millisecond)), a.Policy != "advance", most, func() {
			e.s.Event("Emulation.virtualTimeBudgetExpired", map[string]any{})
		})
	} else {
		v.clock.Halt()
	}
	return map[string]any{"virtualTimeTicksBase": float64(v.base.Sub(ticksFrom).Microseconds()) / 1000}, nil
}

// step hears of the requests, which time waits for.
func (v *virtualTime) step(step any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch e := step.(type) {
	case *fetch.Sent:
		if e.Kind != "icon" && v.open[e.ID] == nil { // the icon is the browser's
			v.open[e.ID] = v.clock.Request()
		}
	case *fetch.Ended:
		if over := v.open[e.ID]; over != nil {
			delete(v.open, e.ID)
			over()
		}
	}
}

// leave lets the clock go like any other from where it is.
func (v *virtualTime) leave() {
	if v.clock != nil {
		v.deaf()
		v.clock.Free()
	}
}

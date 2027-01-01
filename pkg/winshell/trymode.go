package winshell

import (
	"fmt"
	"sync"
	"time"
)

// TryController manages the non-destructive 15-minute Try Mode session and its
// watchdog callback so the stock Windows taskbar & work area are guaranteed to
// return when the timer expires or GoDeep exits.
type TryController struct {
	mu      sync.Mutex
	state   TryModeState
	timer   *time.Timer
	onEnd   func(reason string)
}

// NewTryController creates a Try Mode controller.
func NewTryController(onEnd func(reason string)) *TryController {
	return &TryController{onEnd: onEnd}
}

// Start begins a Try Mode session for minutes (clamped to 1..60, default 15).
func (c *TryController) Start(now time.Time, minutes int, edge BarEdge, hidStockBar bool) TryModeState {
	if minutes <= 0 {
		minutes = 15
	}
	if minutes > 60 {
		minutes = 60
	}
	if edge == "" {
		edge = BarTop
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	dur := time.Duration(minutes) * time.Minute
	c.state = TryModeState{
		Active:      true,
		StartedAt:   now,
		ExpiresAt:   now.Add(dur),
		DurationMin: minutes,
		HidStockBar: hidStockBar,
		BarEdge:     edge,
		RestoreNote: fmt.Sprintf("Try Mode active for %d min (auto-restores taskbar at %s)", minutes, now.Add(dur).Format("15:04:05")),
	}
	if c.onEnd != nil {
		c.timer = time.AfterFunc(dur, func() {
			c.Expire("timer expired")
		})
	}
	return c.state
}

// Expire ends an active Try Mode session and invokes onEnd once.
func (c *TryController) Expire(reason string) TryModeState {
	c.mu.Lock()
	if !c.state.Active {
		st := c.state
		c.mu.Unlock()
		return st
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.state.Active = false
	c.state.RestoreNote = "Restored Windows taskbar (" + reason + ")"
	st := c.state
	cb := c.onEnd
	c.mu.Unlock()
	if cb != nil {
		cb(reason)
	}
	return st
}

// Snapshot returns a copy of the current Try Mode state.
func (c *TryController) Snapshot() TryModeState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

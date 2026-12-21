package input

import "time"

// Tap-to-click thresholds.
const (
	// TapMaxDuration is the maximum duration for a single-finger tap.
	TapMaxDuration = 200 * time.Millisecond
	// TapTwoFingerMaxDuration is the maximum duration for a two-finger tap.
	TapTwoFingerMaxDuration = 220 * time.Millisecond
	// TapMaxMove is the maximum movement distance (in event coordinate units /
	// pixels) a contact may travel and still count as a tap rather than a drag.
	TapMaxMove = 8
)

type tapContact struct {
	startX, startY int32
}

// TapDetector recognizes single-finger and two-finger taps from a stream of
// input.Touch events:
//   - Single-finger tap (< 200ms, < 8px movement) -> button 0 (left click)
//   - Two-finger tap (< 220ms, < 8px movement) -> button 1 (right click)
//
// Any movement >= TapMaxMove, a third contact, or a Cancel() call (such as a
// physical or driver-synthesized Button event during the touch) disqualifies
// the current touch sequence so drags and physical clicks never produce
// spurious or duplicate clicks. Not safe for concurrent use.
type TapDetector struct {
	active     map[uint16]tapContact
	firstDown  time.Time
	maxFingers int
	cancelled  bool
}

// Cancel disqualifies any in-progress touch sequence from triggering a tap.
// Call this when a physical or driver-synthesized Button event or a
// multi-finger swipe occurs.
func (d *TapDetector) Cancel() {
	if len(d.active) > 0 {
		d.cancelled = true
	}
}

// Touch processes one input.Touch event. When the final contact lifts after a
// valid tap, it returns the synthetic button code (0 = left, 1 = right) and
// ok = true.
func (d *TapDetector) Touch(e Event) (button uint16, ok bool) {
	if e.Kind != Touch {
		return 0, false
	}
	now := e.Time
	if now.IsZero() {
		now = time.Now()
	}
	if d.active == nil {
		d.active = make(map[uint16]tapContact, 4)
	}

	if e.Down {
		if len(d.active) == 0 {
			d.firstDown = now
			d.maxFingers = 0
			d.cancelled = false
		}
		c, exists := d.active[e.Code]
		if !exists {
			d.active[e.Code] = tapContact{startX: e.X, startY: e.Y}
			if len(d.active) > d.maxFingers {
				d.maxFingers = len(d.active)
			}
			if d.maxFingers > 2 {
				d.cancelled = true
			}
		} else {
			dx := int64(e.X - c.startX)
			dy := int64(e.Y - c.startY)
			if dx*dx+dy*dy >= TapMaxMove*TapMaxMove {
				d.cancelled = true
			}
		}
		return 0, false
	}

	// Contact lifted.
	if c, exists := d.active[e.Code]; exists {
		dx := int64(e.X - c.startX)
		dy := int64(e.Y - c.startY)
		if dx*dx+dy*dy >= TapMaxMove*TapMaxMove {
			d.cancelled = true
		}
		delete(d.active, e.Code)
	}

	if len(d.active) > 0 {
		return 0, false
	}

	// All contacts lifted: evaluate the completed gesture and reset.
	elapsed := now.Sub(d.firstDown)
	n := d.maxFingers
	cancelled := d.cancelled
	d.firstDown = time.Time{}
	d.maxFingers = 0
	d.cancelled = false

	if cancelled || elapsed < 0 {
		return 0, false
	}
	switch n {
	case 1:
		if elapsed < TapMaxDuration {
			return 0, true
		}
	case 2:
		if elapsed < TapTwoFingerMaxDuration {
			return 1, true
		}
	}
	return 0, false
}

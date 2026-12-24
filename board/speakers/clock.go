package speakers

import "time"

// firstDelay is what Delay says before anything has played.
const firstDelay = 60 * time.Millisecond

// ahead is how long after now the next sample is heard, when written samples
// were given to a device with this rate. Its clock was at position, of which
// it has frequency a second, when the computer's counter was at then; now is
// the counter's now, both in units of 100 ns.
func ahead(written uint64, rate int, position, frequency, then, now uint64) time.Duration {
	if rate <= 0 || frequency == 0 {
		return 0
	}
	d := float64(written)/float64(rate) - float64(position)/float64(frequency)
	if now > then && position > 0 {
		d -= float64(now-then) / 1e7
	}
	return time.Duration(max(0, min(d, 5)) * float64(time.Second))
}

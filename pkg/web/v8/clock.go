package v8

import "time"

// nowMS is the date in milliseconds since 1970.
func (iso *Isolate) nowMS() float64 {
	if iso.Clock != nil {
		return float64(iso.Clock().UnixMilli())
	}
	return float64(time.Now().UnixMilli())
}

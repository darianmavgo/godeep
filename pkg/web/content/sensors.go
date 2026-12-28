package content

import "math"

// Sensor is one that the developer tools make up, for the sensors that scripts can read
// and the events for how the device is held (js/prelude/32_sensors.js).
type Sensor struct {
	ID      int       `json:"id"`              // another one of the same kind has another
	None    bool      `json:"none,omitempty"`  // it is said not to be there
	Least   float64   `json:"least,omitempty"` // how often it can be read in a second; 0: as usual
	Most    float64   `json:"most,omitempty"`
	Reading []float64 `json:"reading,omitempty"` // x, y, z and for an orientation w; nil: nothing yet
	At      int       `json:"at"`                // counts the readings
}

// SensorRate is how many times a second the scripts of p and its frames want to know what
// the sensor of this kind says; 0: none does.
func (p *Page) SensorRate(kind string) float64 {
	if p == nil {
		return 0
	}
	rate := 0.0
	if p.Runtime != nil {
		if v, err := p.Runtime.Call("__sensorRate", kind); err == nil {
			switch v := v.(type) {
			case float64:
				rate = v
			case int64:
				rate = float64(v)
			}
		}
	}
	for _, f := range p.frames {
		if f.page != nil {
			rate = math.Max(rate, f.page.SensorRate(kind))
		}
	}
	return rate
}

// SaysReload tells in the console that sensors which scripts have already don't follow the
// orientation that the developer tools give the device.
func (p *Page) SaysReload() {
	const text = "A reload is required so that the existing AbsoluteOrientationSensor and RelativeOrientationSensor objects on this page use the overridden values that have been provided. To return to the normal behavior, you can either close the inspector or disable the orientation override, and then reload."
	if p != nil {
		p.note(FromJavaScript, "info", text, text)
	}
}

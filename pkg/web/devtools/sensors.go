package devtools

import (
	"maps"
	"math"

	"godeep/pkg/web/content"
)

// The Sensors panel's orientation, and the sensors of the Emulation domain (Chromium's
// device_orientation_handler.cc and emulation_handler.cc). Both make up the same ones.

func init() {
	Register("DeviceOrientation", func(s *Session) Part {
		return Part{Commands: Commands{
			"setDeviceOrientationOverride":   func(c *Call) (any, error) { return s.device.tilt(c) },
			"clearDeviceOrientationOverride": func(*Call) (any, error) { return nil, s.device.level() },
		}}
	})
	Join("Emulation", func(s *Session) Part {
		return Part{Commands: Commands{
			"setSensorOverrideEnabled":       func(c *Call) (any, error) { return s.device.sensor(c) },
			"setSensorOverrideReadings":      func(c *Call) (any, error) { return s.device.reading(c) },
			"getOverriddenSensorInformation": func(c *Call) (any, error) { return s.device.sensorRate(c) },
			"setDevicePostureOverride":       func(c *Call) (any, error) { return s.device.posture(c) },
			"clearDevicePostureOverride":     func(*Call) (any, error) { return nil, s.device.fold("") },
		}}
	})
}

const (
	tilted        = "relative-orientation" // the sensor behind the orientation
	noSuchSensor  = "This sensor type is not being overridden with a virtual sensor"
	alreadySensor = "The specified sensor type is already overridden"
)

// sensorKinds are the sensors that there can be, with the member of a reading that each needs.
var sensorKinds = map[string]string{"absolute-orientation": "quaternion", tilted: "quaternion", "ambient-light": "single",
	"accelerometer": "xyz", "gravity": "xyz", "gyroscope": "xyz", "linear-acceleration": "xyz", "magnetometer": "xyz"}

// putSensor has the page know another sensor of a kind, or none with nil.
func (e *emulation) putSensor(kind string, to *content.Sensor) {
	all := maps.Clone(e.now.Sensors) // the page has the old ones
	if all == nil {
		all = map[string]content.Sensor{}
	}
	if delete(all, kind); to != nil {
		all[kind] = *to
	}
	e.now.Sensors = all
	e.apply()
}

func (e *emulation) newSensor() *content.Sensor {
	e.sensors++
	return &content.Sensor{ID: e.sensors}
}

func (e *emulation) sensor(c *Call) (any, error) {
	var a struct {
		Enabled  bool   `json:"enabled"`
		Type     string `json:"type"`
		Metadata *struct {
			Available *bool    `json:"available"`
			Least     *float64 `json:"minimumFrequency"`
			Most      *float64 `json:"maximumFrequency"`
		} `json:"metadata"`
	}
	if err := need(c, "enabled", "type"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if sensorKinds[a.Type] == "" {
		return nil, invalid("Invalid sensor type: %s", a.Type)
	}
	_, is := e.now.Sensors[a.Type]
	if !a.Enabled {
		if is && !(a.Type == tilted && e.tilts) {
			e.putSensor(a.Type, nil)
		}
		return nil, nil
	}
	made := e.newSensor()
	if m := a.Metadata; m != nil {
		if m.Least != nil && m.Most != nil && *m.Least > *m.Most {
			return nil, invalid("The specified minimum frequency is higher than the maximum frequency")
		}
		made.None = m.Available != nil && !*m.Available
		if m.Least != nil {
			made.Least = *m.Least
		}
		if m.Most != nil {
			made.Most = *m.Most
		}
	}
	if is {
		return nil, invalid(alreadySensor)
	}
	e.putSensor(a.Type, made)
	return nil, nil
}

func (e *emulation) reading(c *Call) (any, error) {
	type xyz struct{ X, Y, Z, W float64 }
	var a struct {
		Type    string `json:"type"`
		Reading struct {
			Single *struct {
				Value float64 `json:"value"`
			} `json:"single"`
			XYZ        *xyz `json:"xyz"`
			Quaternion *xyz `json:"quaternion"`
		} `json:"reading"`
	}
	if err := need(c, "type", "reading"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	var now []float64
	r := a.Reading
	switch sensorKinds[a.Type] {
	case "":
		return nil, invalid("Invalid sensor type: %s", a.Type)
	case "single":
		if r.Single == nil {
			return nil, invalid("This sensor type requires a 'single' parameter")
		}
		now = []float64{r.Single.Value}
	case "xyz":
		if r.XYZ == nil {
			return nil, invalid("This sensor type requires an 'xyz' parameter")
		}
		now = []float64{r.XYZ.X, r.XYZ.Y, r.XYZ.Z}
	default:
		if r.Quaternion == nil {
			return nil, invalid("This sensor type requires a 'quaternion' parameter")
		}
		now = []float64{r.Quaternion.X, r.Quaternion.Y, r.Quaternion.Z, r.Quaternion.W}
	}
	is, ok := e.now.Sensors[a.Type]
	if !ok || a.Type == tilted && e.tilts {
		return nil, invalid(noSuchSensor)
	}
	is.Reading = now
	is.At++
	e.putSensor(a.Type, &is)
	return nil, nil
}

func (e *emulation) sensorRate(c *Call) (any, error) {
	var a struct {
		Type string `json:"type"`
	}
	if err := need(c, "type"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if sensorKinds[a.Type] == "" {
		return nil, invalid("Invalid sensor type: %s", a.Type)
	}
	if _, ok := e.now.Sensors[a.Type]; !ok || a.Type == tilted && e.tilts {
		return nil, invalid(noSuchSensor)
	}
	return map[string]float64{"requestedSamplingFrequency": e.s.Page().SensorRate(a.Type)}, nil
}

// tilt turns the device.
func (e *emulation) tilt(c *Call) (any, error) {
	var a struct{ Alpha, Beta, Gamma float64 }
	if err := need(c, "alpha", "beta", "gamma"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if !(a.Alpha >= 0 && a.Alpha < 360 && a.Beta >= -180 && a.Beta < 180 && a.Gamma >= -90 && a.Gamma < 90) {
		return nil, invalid("Failed to convert Euler angles to quaternions. Invalid alpha, beta, or gamma value.")
	}
	is, ok := e.now.Sensors[tilted]
	if ok && !e.tilts {
		return nil, invalid("The 'relative-orientation' sensor type is already overridden, possibly by the Emulation domain.")
	}
	if !ok {
		is = *e.newSensor()
		e.now.Tilts++
		e.tilts = true
		e.s.Page().SaysReload()
	}
	is.Reading = turned(a.Alpha, a.Beta, a.Gamma)
	is.At++
	e.putSensor(tilted, &is)
	return nil, nil
}

// level gives the device its own orientation back.
func (e *emulation) level() error {
	if e.tilts {
		e.tilts = false
		e.now.Tilts++
		e.putSensor(tilted, nil)
	}
	return nil
}

// turned is the quaternion of a device with these angles in degrees
// (orientation_util.cc, ComputeQuaternionFromEulerAngles).
func turned(alpha, beta, gamma float64) []float64 {
	sx, cx := math.Sincos(beta * math.Pi / 360)
	sy, cy := math.Sincos(gamma * math.Pi / 360)
	sz, cz := math.Sincos(alpha * math.Pi / 360)
	return []float64{sx*cy*cz - cx*sy*sz, cx*sy*cz + sx*cy*sz, cx*cy*sz + sx*sy*cz, cx*cy*cz - sx*sy*sz}
}

func (e *emulation) posture(c *Call) (any, error) {
	var a struct {
		Posture struct {
			Type string `json:"type"`
		} `json:"posture"`
	}
	if err := need(c, "posture"); err != nil {
		return nil, err
	}
	if err := c.Bind(&a); err != nil {
		return nil, err
	}
	if a.Posture.Type != "folded" && a.Posture.Type != "continuous" {
		return nil, invalid("Invalid posture type")
	}
	return nil, e.fold(a.Posture.Type)
}

func (e *emulation) fold(posture string) error {
	if e.now.Posture != posture {
		e.now.Posture = posture
		e.apply()
	}
	return nil
}

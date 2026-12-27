package js

import "time"

// SetPlace is v8.Isolate.SetPlace.
func (r *Runtime) SetPlace(zone, locale string) (zoneOK, localeOK bool) {
	if r == nil || r.v8iso == nil {
		return false, false
	}
	zoneOK, localeOK = r.v8iso.SetPlace(zone, locale)
	if zoneOK && localeOK {
		r.zone = r.v8iso.Zone()
	}
	return zoneOK, localeOK
}

func (r *Runtime) localZone() *time.Location {
	if r.zone != nil {
		return r.zone
	}
	return time.Local
}

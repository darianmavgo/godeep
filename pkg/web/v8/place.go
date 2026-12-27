package v8

import "time"

// place is where scripts are to believe they are, for the developer tools.
type place struct {
	zone         *time.Location // nil: this computer's
	name, locale string         // of the zone; "" as nil
}

// SetPlace has Date, Intl and Temporal use a time zone, such as "Asia/Tokyo", and a
// language of another place; "" is this computer's. It reports which of them there are,
// and leaves everything as it is unless both are.
func (iso *Isolate) SetPlace(zone, locale string) (zoneOK, localeOK bool) {
	p, zoneOK, localeOK := placeOf(zone, locale)
	if !zoneOK || !localeOK {
		return zoneOK, localeOK
	}
	if iso.place = &p; p == (place{}) {
		iso.place = nil
	}
	return true, true
}

// KnowsPlace reports what SetPlace would.
func KnowsPlace(zone, locale string) (zoneOK, localeOK bool) {
	_, zoneOK, localeOK = placeOf(zone, locale)
	return zoneOK, localeOK
}

func placeOf(zone, locale string) (p place, zoneOK, localeOK bool) {
	p.locale, zoneOK, localeOK = locale, true, true
	if zone != "" {
		if z, name, ok := fixedZone(zone); ok {
			p.zone, p.name = z, name
		} else {
			p.zone, p.name = loadZone(zone)
			zoneOK = p.zone != nil
		}
	}
	if locale != "" {
		_, localeOK = parseLocale(locale)
	}
	return p, zoneOK, localeOK
}

func (iso *Isolate) localZone() *time.Location {
	if iso.place != nil && iso.place.zone != nil {
		return iso.place.zone
	}
	return time.Local
}

func (iso *Isolate) zoneName() string {
	if iso.place != nil && iso.place.zone != nil {
		return iso.place.name
	}
	return hostZone()
}

func (iso *Isolate) localeName() string {
	if iso.place != nil && iso.place.locale != "" {
		if t, _ := parseLocale(iso.place.locale); true {
			if _, ok := t.available(); ok {
				return iso.place.locale
			}
		}
	}
	return defaultLocale
}

// Zone is the time zone that scripts are in.
func (iso *Isolate) Zone() *time.Location { return iso.localZone() }

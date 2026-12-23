package sh

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata" // the zones; godeep has no /usr/share/zoneinfo

	"godeep/kernel/proc"
	"godeep/pkg/settings"
)

// The time zone and the calendar: keys zone and week_start of clock.config
// in godeep.db, beside date_format.

const defZone = "America/New_York"

// clockPref is what clock.config says.
type clockPref struct {
	Zone   string
	Sunday bool   // weeks start on Sunday
	Format string // date_format as the person wrote it; "": the bar's own
	loc    *time.Location
}

var deskClock atomic.Pointer[clockPref] // as of the last readClock

// deskZone is the zone times are shown in: the one chosen, else the host's
// own, or New York on godeep.
func deskZone() *time.Location {
	if c := deskClock.Load(); c != nil {
		return c.loc
	}
	return homeZone()
}

func homeZone() *time.Location {
	if runtime.GOOS == "godeep" {
		if l, err := time.LoadLocation(defZone); err == nil {
			return l
		}
	}
	return time.Local
}

func deskNow(env Env) time.Time { return wallNow(env)().In(deskZone()) }

// loadZone is a zone by its name, with a capital or not and with spaces
// for underscores ("europe/berlin", "America/New York").
func loadZone(name string) (string, *time.Location, error) {
	name = strings.ReplaceAll(strings.TrimSpace(name), " ", "_")
	if name == "" || strings.EqualFold(name, "local") {
		return "", nil, errors.New("a time zone is a name like Europe/Berlin")
	}
	for _, z := range zones {
		if _, city, _ := strings.Cut(z, "/"); strings.EqualFold(z, name) || strings.EqualFold(city, name) {
			l, err := time.LoadLocation(z)
			return z, l, err
		}
	}
	if l, err := time.LoadLocation(name); err == nil {
		return name, l, nil
	}
	return "", nil, fmt.Errorf("no time zone %q (a name like Europe/Berlin; timezone list)", name)
}

// readClock takes clock.config from the database.
func readClock(ctx context.Context, st *settings.Store) clockPref {
	c := clockPref{loc: homeZone()}
	if c.loc != time.Local {
		c.Zone = defZone
	}
	var zone, week string
	if ok, err := st.Get(ctx, settings.ClockConfig, "zone", &zone); err == nil && ok {
		if name, l, err := loadZone(zone); err == nil {
			c.Zone, c.loc = name, l
		}
	}
	if ok, err := st.Get(ctx, settings.ClockConfig, "week_start", &week); err == nil && ok {
		c.Sunday = week == "sunday"
	}
	_, _ = st.Get(ctx, settings.ClockConfig, "date_format", &c.Format)
	deskClock.Store(&c)
	setLocal(c.loc)
	return c
}

// setLocal makes loc the zone of time.Local on godeep, where no host sets it:
// web pages (Date, Intl, Temporal) and log times read that one.
func setLocal(loc *time.Location) {
	if runtime.GOOS == "godeep" && time.Local.String() != loc.String() {
		time.Local = loc
	}
}

// setClock stores one key of clock.config and applies it.
func setClock(ctx context.Context, env Env, key, value string) error {
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	if key == "zone" {
		if value, _, err = loadZone(value); err != nil {
			return err
		}
	}
	if value == "" {
		err = st.Delete(ctx, settings.ClockConfig, key)
	} else {
		err = st.Put(ctx, settings.ClockConfig, key, value)
	}
	if err == nil {
		readClock(ctx, st)
	}
	return err
}

func init() {
	builtins["timezone"] = builtin{"timezone [ZONE | list [TEXT]]: the time zone (Europe/Berlin), with its summer time", timezoneCmd}
}

func timezoneCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 0 && args[0] == "list" {
		for _, z := range findZones(strings.Join(args[1:], " ")) {
			fmt.Fprintf(env.out(), "%-32s %s\n", z, zoneTime(env, z))
		}
		return nil
	}
	if len(args) > 0 {
		if err := setClock(ctx, env, "zone", strings.Join(args, " ")); err != nil {
			return err
		}
	}
	st, err := godeepDB(ctx, env)
	if err != nil {
		return err
	}
	c := readClock(ctx, st)
	now := deskNow(env)
	fmt.Fprintf(env.out(), "%s: %s\n", orDash(c.Zone), now.Format("Mon 2 Jan 2006 15:04 MST (-07:00)"))
	return nil
}

// zoneTime is the time there now.
func zoneTime(env Env, zone string) string {
	l, err := time.LoadLocation(zone)
	if err != nil {
		return ""
	}
	return wallNow(env)().In(l).Format("15:04 -07:00")
}

// findZones are the listed zones with every word of text in them.
func findZones(text string) []string {
	var out []string
next:
	for _, z := range zones {
		for _, w := range strings.Fields(strings.ToLower(strings.ReplaceAll(text, "_", " "))) {
			if !strings.Contains(strings.ToLower(strings.ReplaceAll(z, "_", " ")), w) {
				continue next
			}
		}
		out = append(out, z)
	}
	return out
}

// zones are the ones offered, west to east. Every other IANA name works
// too.
var zones = strings.Fields(`
Pacific/Honolulu America/Anchorage America/Los_Angeles America/Vancouver America/Tijuana America/Phoenix
America/Denver America/Edmonton America/Chicago America/Winnipeg America/Mexico_City America/Guatemala
America/New_York America/Toronto America/Detroit America/Havana America/Jamaica America/Panama America/Bogota
America/Lima America/Guayaquil America/Halifax America/Puerto_Rico America/Caracas America/La_Paz America/Santiago
America/St_Johns America/Sao_Paulo America/Argentina/Buenos_Aires America/Montevideo Atlantic/Azores
Atlantic/Reykjavik Europe/London Europe/Dublin Europe/Lisbon Africa/Casablanca Africa/Accra Africa/Lagos
Europe/Paris Europe/Madrid Europe/Berlin Europe/Zurich Europe/Vienna Europe/Rome Europe/Amsterdam Europe/Brussels
Europe/Copenhagen Europe/Oslo Europe/Stockholm Europe/Warsaw Europe/Prague Europe/Budapest Europe/Belgrade
Africa/Tunis Africa/Cairo Africa/Johannesburg Europe/Athens Europe/Helsinki Europe/Bucharest Europe/Sofia
Europe/Kyiv Asia/Jerusalem Asia/Beirut Europe/Istanbul Europe/Moscow Africa/Nairobi Asia/Baghdad Asia/Riyadh
Asia/Tehran Asia/Dubai Asia/Baku Asia/Tbilisi Asia/Kabul Asia/Karachi Asia/Tashkent Asia/Kolkata Asia/Colombo
Asia/Kathmandu Asia/Dhaka Asia/Almaty Asia/Yangon Asia/Bangkok Asia/Ho_Chi_Minh Asia/Jakarta Asia/Singapore
Asia/Kuala_Lumpur Asia/Manila Asia/Hong_Kong Asia/Shanghai Asia/Taipei Australia/Perth Asia/Seoul Asia/Tokyo
Australia/Adelaide Australia/Darwin Australia/Brisbane Australia/Sydney Australia/Melbourne Australia/Hobart
Pacific/Guam Pacific/Noumea Pacific/Auckland Pacific/Fiji Pacific/Tongatapu Pacific/Apia UTC`)

// clockFormats are the bar clocks offered in Settings, as Go layouts
// (date_format takes any).
var clockFormats = []struct{ name, layout string }{
	{"Thu 15:04", "Mon 15:04"}, {"Thu 3:04 PM", "Mon 3:04 PM"},
	{"Thu 17 Dec 15:04", "Mon 2 Jan 15:04"}, {"Thu Dec 17 3:04 PM", "Mon Jan 2 3:04 PM"},
	{"2026-12-17 15:04", "2006-01-02 15:04"},
}

func deskSunday() bool {
	c := deskClock.Load()
	return c != nil && c.Sunday
}

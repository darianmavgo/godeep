package sh

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type unitDef struct {
	group  string
	factor float64 // to base unit in group
	label  string
}

var unitTable = map[string]unitDef{
	// Length (base: meter)
	"mm":     {"len", 0.001, "mm"},
	"cm":     {"len", 0.01, "cm"},
	"m":      {"len", 1, "m"},
	"meter":  {"len", 1, "m"},
	"meters": {"len", 1, "m"},
	"km":     {"len", 1000, "km"},
	"in":     {"len", 0.0254, "in"},
	"inch":   {"len", 0.0254, "in"},
	"inches": {"len", 0.0254, "in"},
	"ft":     {"len", 0.3048, "ft"},
	"foot":   {"len", 0.3048, "ft"},
	"feet":   {"len", 0.3048, "ft"},
	"yd":     {"len", 0.9144, "yd"},
	"yard":   {"len", 0.9144, "yd"},
	"yards":  {"len", 0.9144, "yd"},
	"mi":     {"len", 1609.344, "mi"},
	"mile":   {"len", 1609.344, "mi"},
	"miles":  {"len", 1609.344, "mi"},

	// Mass (base: gram)
	"mg":     {"mass", 0.001, "mg"},
	"g":      {"mass", 1, "g"},
	"gram":   {"mass", 1, "g"},
	"grams":  {"mass", 1, "g"},
	"kg":     {"mass", 1000, "kg"},
	"oz":     {"mass", 28.349523125, "oz"},
	"ounce":  {"mass", 28.349523125, "oz"},
	"ounces": {"mass", 28.349523125, "oz"},
	"lb":     {"mass", 453.59237, "lb"},
	"lbs":    {"mass", 453.59237, "lb"},
	"pound":  {"mass", 453.59237, "lb"},
	"pounds": {"mass", 453.59237, "lb"},

	// Data (base: byte)
	"b":   {"data", 1, "B"},
	"kb":  {"data", 1000, "KB"},
	"mb":  {"data", 1e6, "MB"},
	"gb":  {"data", 1e9, "GB"},
	"tb":  {"data", 1e12, "TB"},
	"kib": {"data", 1024, "KiB"},
	"mib": {"data", 1024 * 1024, "MiB"},
	"gib": {"data", 1024 * 1024 * 1024, "GiB"},
	"tib": {"data", 1024 * 1024 * 1024 * 1024, "TiB"},
}

var tempUnits = map[string]string{
	"c":          "°C",
	"celsius":    "°C",
	"f":          "°F",
	"fahrenheit": "°F",
	"k":          "K",
	"kelvin":     "K",
}

var fixedZones = map[string]int{
	"utc":  0,
	"gmt":  0,
	"est":  -5 * 3600,
	"edt":  -4 * 3600,
	"cst":  -6 * 3600,
	"cdt":  -5 * 3600,
	"mst":  -7 * 3600,
	"mdt":  -6 * 3600,
	"pst":  -8 * 3600,
	"pdt":  -7 * 3600,
	"cet":  1 * 3600,
	"cest": 2 * 3600,
	"ist":  5*3600 + 1800,
	"jst":  9 * 3600,
	"aest": 10 * 3600,
}

// convertQuery parses unit and time-zone conversions for Spotlight:
//   - "100 km to mi"
//   - "72 f in c"
//   - "4 gb to mib"
//   - "3pm pst in est"
//   - "14:30 utc to est"
//   - "now in utc"
func convertQuery(q string, now time.Time) (answer, detail string, ok bool) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(q)))
	if len(fields) == 3 && (fields[1] == "to" || fields[1] == "in") && fields[0] == "now" {
		off, found := fixedZones[fields[2]]
		if !found {
			return "", "", false
		}
		tz := strings.ToUpper(fields[2])
		dst := now.In(time.FixedZone(tz, off))
		return dst.Format("15:04 " + tz), "Current time · Return copies", true
	}
	if len(fields) != 4 || (fields[2] != "to" && fields[2] != "in") {
		return "", "", false
	}
	// Check time-zone conversion first.
	if fromOff, ok1 := fixedZones[fields[1]]; ok1 {
		if toOff, ok2 := fixedZones[fields[3]]; ok2 {
			if t, okT := parseClockTime(fields[0], now, fields[1], fromOff); okT {
				toName := strings.ToUpper(fields[3])
				dst := t.In(time.FixedZone(toName, toOff))
				return dst.Format("3:04 PM " + toName), fmt.Sprintf("%s → %s · Return copies", t.Format("3:04 PM "+strings.ToUpper(fields[1])), dst.Format("15:04")), true
			}
		}
	}

	val, err := strconv.ParseFloat(strings.ReplaceAll(fields[0], ",", ""), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return "", "", false
	}
	from, to := fields[1], fields[3]

	// Temperature conversion.
	if fl, ok1 := tempUnits[from]; ok1 {
		if tl, ok2 := tempUnits[to]; ok2 {
			var c float64
			switch fl {
			case "°C":
				c = val
			case "°F":
				c = (val - 32) * 5 / 9
			case "K":
				c = val - 273.15
			}
			var out float64
			switch tl {
			case "°C":
				out = c
			case "°F":
				out = c*9/5 + 32
			case "K":
				out = c + 273.15
			}
			return fmt.Sprintf("%s %s", formatNum(out), tl), fmt.Sprintf("%s %s → %s · Return copies", formatNum(val), fl, tl), true
		}
	}

	// Factor-based units (length, mass, data).
	fu, ok1 := unitTable[from]
	tu, ok2 := unitTable[to]
	if !ok1 || !ok2 || fu.group != tu.group {
		return "", "", false
	}
	out := val * fu.factor / tu.factor
	return fmt.Sprintf("%s %s", formatNum(out), tu.label), fmt.Sprintf("%s %s → %s · Return copies", formatNum(val), fu.label, tu.label), true
}

func formatNum(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-9 && math.Abs(v) < 1e12 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func parseClockTime(s string, ref time.Time, zone string, offset int) (time.Time, bool) {
	loc := time.FixedZone(strings.ToUpper(zone), offset)
	base := ref.In(loc)
	for _, layout := range []string{"3:04pm", "3pm", "15:04", "15"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return time.Date(base.Year(), base.Month(), base.Day(), t.Hour(), t.Minute(), 0, 0, loc), true
		}
	}
	return time.Time{}, false
}

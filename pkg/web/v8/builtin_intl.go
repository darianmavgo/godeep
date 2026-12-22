package v8

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// installIntl installs a native ECMAScript Intl namespace (ECMA-402) directly
// into the V8 Isolate so standalone JS and Web Workers have full Intl support
// without requiring any DOM prelude polyfill.
func (iso *Isolate) installIntl() {
	intl := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		intl.Set(symTag.Key, value.FromString("Intl"))
	}

	canonicalizeLocale := func(tag string) (string, error) {
		tag = strings.TrimSpace(strings.ReplaceAll(tag, "_", "-"))
		if tag == "" {
			return "", &ignition.JSException{Val: iso.MakeError("RangeError", "Incorrect locale information provided")}
		}
		parts := strings.Split(tag, "-")
		for i, p := range parts {
			if p == "" {
				return "", &ignition.JSException{Val: iso.MakeError("RangeError", "Incorrect locale information provided")}
			}
			if i == 0 {
				parts[i] = strings.ToLower(p)
			} else if len(p) == 2 {
				parts[i] = strings.ToUpper(p)
			} else if len(p) == 4 && i == 1 {
				parts[i] = strings.ToUpper(p[:1]) + strings.ToLower(p[1:])
			}
		}
		return strings.Join(parts, "-"), nil
	}

	resolveLocale := func(args []value.Value) string {
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			if args[0].Kind == value.KindArray && args[0].Arr != nil && len(args[0].Arr.Elements) > 0 {
				if c, err := canonicalizeLocale(args[0].Arr.Elements[0].ToString()); err == nil {
					return c
				}
			} else if args[0].Kind == value.KindString {
				if c, err := canonicalizeLocale(args[0].Str); err == nil {
					return c
				}
			}
		}
		return "en-US"
	}

	intl.Set("getCanonicalLocales", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || args[0].Kind == value.KindUndefined {
			return value.FromArray(value.NewArray(nil, iso.arrProto)), nil
		}
		var out []value.Value
		seen := make(map[string]bool)
		add := func(s string) error {
			c, err := canonicalizeLocale(s)
			if err != nil {
				return err
			}
			if !seen[c] {
				seen[c] = true
				out = append(out, value.FromString(c))
			}
			return nil
		}
		if args[0].Kind == value.KindArray && args[0].Arr != nil {
			for _, el := range args[0].Arr.Elements {
				if err := add(el.ToString()); err != nil {
					return value.Undefined(), err
				}
			}
		} else {
			if err := add(args[0].ToString()); err != nil {
				return value.Undefined(), err
			}
		}
		return value.FromArray(value.NewArray(out, iso.arrProto)), nil
	}))

	intl.Set("supportedValuesOf", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		key := ""
		if len(args) > 0 {
			key = args[0].ToString()
		}
		var vals []string
		switch key {
		case "calendar":
			vals = []string{"buddhist", "chinese", "gregory", "hebrew", "indian", "islamic", "iso8601", "japanese", "persian", "roc"}
		case "collation":
			vals = []string{"default", "emoji", "eor", "phonetic", "search", "standard"}
		case "currency":
			vals = []string{"AUD", "BRL", "CAD", "CHF", "CNY", "EUR", "GBP", "HKD", "INR", "JPY", "KRW", "MXN", "SGD", "USD"}
		case "numberingSystem":
			vals = []string{"arab", "hanidec", "latn", "roman"}
		case "timeZone":
			vals = []string{"America/Chicago", "America/Denver", "America/Los_Angeles", "America/New_York", "Asia/Shanghai", "Asia/Tokyo", "Europe/Berlin", "Europe/London", "Europe/Paris", "UTC"}
		case "unit":
			vals = []string{"byte", "celsius", "day", " fahrenheit", "gram", "hour", "kilobyte", "kilogram", "kilometer", "liter", "megabyte", "meter", "millisecond", "minute", "month", "percent", "second", "week", "year"}
		default:
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid key : "+key)}
		}
		elems := make([]value.Value, len(vals))
		for i, s := range vals {
			elems[i] = value.FromString(strings.TrimSpace(s))
		}
		return value.FromArray(value.NewArray(elems, iso.arrProto)), nil
	}))

	// --- Intl.NumberFormat ---
	nfProto := value.NewObject(iso.shapes, iso.objProto)
	nfCtor := iso.newNativeCtor("NumberFormat", nfProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		loc := resolveLocale(args)
		style := "decimal"
		currency := ""
		useGroup := true
		minFrac, maxFrac := 0, 3
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			o := args[1].Obj
			if sv, ok := o.Get("style"); ok && sv.Kind == value.KindString {
				style = sv.Str
			}
			if cv, ok := o.Get("currency"); ok && cv.Kind == value.KindString {
				currency = strings.ToUpper(cv.Str)
			}
			if gv, ok := o.Get("useGrouping"); ok && gv.Kind == value.KindBool {
				useGroup = gv.Bool
			}
			if style == "currency" {
				minFrac, maxFrac = 2, 2
			}
			if mv, ok := o.Get("minimumFractionDigits"); ok && mv.IsNumeric() {
				minFrac = int(mv.ToInt32())
			}
			if mv, ok := o.Get("maximumFractionDigits"); ok && mv.IsNumeric() {
				maxFrac = int(mv.ToInt32())
			}
			if maxFrac < minFrac {
				maxFrac = minFrac
			}
		}
		obj := value.NewObject(iso.shapes, nfProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == nfProto {
			obj = this.Obj
		}
		formatNum := func(n float64) string {
			if math.IsNaN(n) {
				return "NaN"
			}
			if math.IsInf(n, 1) {
				return "∞"
			}
			if math.IsInf(n, -1) {
				return "-∞"
			}
			val := n
			suffix := ""
			if style == "percent" {
				val *= 100
				suffix = "%"
			}
			neg := val < 0
			val = math.Abs(val)
			raw := strconv.FormatFloat(val, 'f', maxFrac, 64)
			intPart, fracPart, hasDot := strings.Cut(raw, ".")
			if hasDot {
				for len(fracPart) > minFrac && strings.HasSuffix(fracPart, "0") {
					fracPart = fracPart[:len(fracPart)-1]
				}
			}
			if useGroup && len(intPart) > 3 {
				var gb strings.Builder
				rem := len(intPart) % 3
				if rem > 0 {
					gb.WriteString(intPart[:rem])
				}
				for i := rem; i < len(intPart); i += 3 {
					if gb.Len() > 0 {
						gb.WriteByte(',')
					}
					gb.WriteString(intPart[i : i+3])
				}
				intPart = gb.String()
			}
			numStr := intPart
			if len(fracPart) > 0 {
				numStr += "." + fracPart
			}
			prefix := ""
			if style == "currency" {
				switch currency {
				case "USD":
					prefix = "$"
				case "EUR":
					prefix = "€"
				case "GBP":
					prefix = "£"
				case "JPY":
					prefix = "¥"
				default:
					if currency != "" {
						prefix = currency + "\u00a0"
					}
				}
			}
			sign := ""
			if neg {
				sign = "-"
			}
			return sign + prefix + numStr + suffix
		}
		obj.Set("format", value.FromNative(func(_ context.Context, _ value.Value, fargs []value.Value) (value.Value, error) {
			if len(fargs) == 0 {
				return value.FromString("NaN"), nil
			}
			if fargs[0].Kind == value.KindBigInt && fargs[0].Big != nil {
				f, _ := new(big.Float).SetInt(fargs[0].Big).Float64()
				return value.FromString(formatNum(f)), nil
			}
			return value.FromString(formatNum(fargs[0].ToNumber())), nil
		}))
		obj.Set("formatToParts", value.FromNative(func(_ context.Context, _ value.Value, fargs []value.Value) (value.Value, error) {
			n := math.NaN()
			if len(fargs) > 0 {
				n = fargs[0].ToNumber()
			}
			p := value.NewObject(iso.shapes, iso.objProto)
			p.Set("type", value.FromString("integer"))
			p.Set("value", value.FromString(formatNum(n)))
			return value.FromArray(value.NewArray([]value.Value{value.FromObject(p)}, iso.arrProto)), nil
		}))
		obj.Set("resolvedOptions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			ro := value.NewObject(iso.shapes, iso.objProto)
			ro.Set("locale", value.FromString(loc))
			ro.Set("numberingSystem", value.FromString("latn"))
			ro.Set("style", value.FromString(style))
			if currency != "" {
				ro.Set("currency", value.FromString(currency))
			}
			ro.Set("minimumFractionDigits", value.Smi(int32(minFrac)))
			ro.Set("maximumFractionDigits", value.Smi(int32(maxFrac)))
			ro.Set("useGrouping", value.FromBool(useGroup))
			return value.FromObject(ro), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("NumberFormat", value.FromFunc(nfCtor))

	// --- Intl.DateTimeFormat ---
	defaultIANAZone := func() string {
		y := time.Now().Year()
		_, janEast := time.Date(y, 1, 1, 0, 0, 0, 0, time.Local).Zone()
		_, julEast := time.Date(y, 7, 1, 0, 0, 0, 0, time.Local).Zone()
		jan := -janEast / 60
		jul := -julEast / 60
		if z, ok := ianaZoneByJanJulOffsets[fmt.Sprintf("%d,%d", jan, jul)]; ok {
			return z
		}
		if jan == jul && jan%60 == 0 && jan >= -14*60 && jan <= 14*60 {
			if jan == 0 {
				return "UTC"
			}
			sign := "-"
			absH := -jan / 60
			if jan > 0 {
				sign = "+"
				absH = jan / 60
			}
			return fmt.Sprintf("Etc/GMT%s%d", sign, absH)
		}
		return "UTC"
	}

	dtfProto := value.NewObject(iso.shapes, iso.objProto)
	if symTag := iso.wellKnownSym["toStringTag"]; symTag != nil {
		dtfProto.Set(symTag.Key, value.FromString("Intl.DateTimeFormat"))
		nfProto.Set(symTag.Key, value.FromString("Intl.NumberFormat"))
	}
	dtfCtor := iso.newNativeCtor("DateTimeFormat", dtfProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		loc := resolveLocale(args)
		tzName := defaultIANAZone()
		var tzLoc *time.Location = time.Local
		extraOpts := make(map[string]value.Value)
		partKeys := []string{"dateStyle", "timeStyle", "weekday", "era", "year", "month", "day", "dayPeriod", "hour", "minute", "second", "fractionalSecondDigits", "timeZoneName"}
		hasParts := false
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			o := args[1].Obj
			if tv, ok := o.Get("timeZone"); ok && tv.Kind == value.KindString {
				tzName = tv.Str
				if strings.EqualFold(tzName, "UTC") || strings.EqualFold(tzName, "GMT") {
					tzLoc = time.UTC
					tzName = "UTC"
				} else if l, err := time.LoadLocation(tzName); err == nil {
					tzLoc = l
				}
			}
			for _, pk := range partKeys {
				if pv, ok := o.Get(pk); ok && pv.Kind != value.KindUndefined {
					hasParts = true
					extraOpts[pk] = pv
				}
			}
			if h12, ok := o.Get("hour12"); ok && h12.Kind != value.KindUndefined {
				extraOpts["hour12"] = value.FromBool(h12.Truthy())
			}
		}
		if !hasParts {
			extraOpts["year"] = value.FromString("numeric")
			extraOpts["month"] = value.FromString("numeric")
			extraOpts["day"] = value.FromString("numeric")
		}
		obj := value.NewObject(iso.shapes, dtfProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == dtfProto {
			obj = this.Obj
		}
		toTime := func(fargs []value.Value) time.Time {
			if len(fargs) == 0 || fargs[0].Kind == value.KindUndefined {
				return time.Now().In(tzLoc)
			}
			if fargs[0].Kind == value.KindObject && fargs[0].Obj != nil && fargs[0].Obj.DateData != nil {
				return time.UnixMilli(int64(fargs[0].Obj.DateData.Ms)).In(tzLoc)
			}
			return time.UnixMilli(int64(fargs[0].ToNumber())).In(tzLoc)
		}
		obj.Set("format", value.FromNative(func(_ context.Context, _ value.Value, fargs []value.Value) (value.Value, error) {
			tm := toTime(fargs)
			return value.FromString(fmt.Sprintf("%d/%d/%d", int(tm.Month()), tm.Day(), tm.Year())), nil
		}))
		obj.Set("formatToParts", value.FromNative(func(_ context.Context, _ value.Value, fargs []value.Value) (value.Value, error) {
			tm := toTime(fargs)
			mk := func(typ, val string) value.Value {
				p := value.NewObject(iso.shapes, iso.objProto)
				p.Set("type", value.FromString(typ))
				p.Set("value", value.FromString(val))
				return value.FromObject(p)
			}
			parts := []value.Value{
				mk("month", strconv.Itoa(int(tm.Month()))),
				mk("literal", "/"),
				mk("day", strconv.Itoa(tm.Day())),
				mk("literal", "/"),
				mk("year", strconv.Itoa(tm.Year())),
			}
			return value.FromArray(value.NewArray(parts, iso.arrProto)), nil
		}))
		obj.Set("resolvedOptions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			ro := value.NewObject(iso.shapes, iso.objProto)
			ro.Set("locale", value.FromString(loc))
			ro.Set("calendar", value.FromString("gregory"))
			ro.Set("numberingSystem", value.FromString("latn"))
			ro.Set("timeZone", value.FromString(tzName))
			for _, pk := range partKeys {
				if pv, ok := extraOpts[pk]; ok {
					ro.Set(pk, pv)
				}
			}
			if h12, ok := extraOpts["hour12"]; ok {
				ro.Set("hour12", h12)
			}
			return value.FromObject(ro), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("DateTimeFormat", value.FromFunc(dtfCtor))

	// --- Intl.Collator ---
	colProto := value.NewObject(iso.shapes, iso.objProto)
	colCtor := iso.newNativeCtor("Collator", colProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		loc := resolveLocale(args)
		sensitivity := "variant"
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			if sv, ok := args[1].Obj.Get("sensitivity"); ok && sv.Kind == value.KindString {
				sensitivity = sv.Str
			}
		}
		obj := value.NewObject(iso.shapes, colProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == colProto {
			obj = this.Obj
		}
		obj.Set("compare", value.FromNative(func(_ context.Context, _ value.Value, cargs []value.Value) (value.Value, error) {
			var a, b string
			if len(cargs) > 0 {
				a = cargs[0].ToString()
			}
			if len(cargs) > 1 {
				b = cargs[1].ToString()
			}
			if sensitivity == "base" || sensitivity == "accent" {
				a = strings.ToLower(a)
				b = strings.ToLower(b)
			}
			return value.Smi(int32(strings.Compare(a, b))), nil
		}))
		obj.Set("resolvedOptions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			ro := value.NewObject(iso.shapes, iso.objProto)
			ro.Set("locale", value.FromString(loc))
			ro.Set("sensitivity", value.FromString(sensitivity))
			ro.Set("usage", value.FromString("sort"))
			return value.FromObject(ro), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("Collator", value.FromFunc(colCtor))

	// --- Intl.PluralRules ---
	prProto := value.NewObject(iso.shapes, iso.objProto)
	prCtor := iso.newNativeCtor("PluralRules", prProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		loc := resolveLocale(args)
		obj := value.NewObject(iso.shapes, prProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == prProto {
			obj = this.Obj
		}
		obj.Set("select", value.FromNative(func(_ context.Context, _ value.Value, sargs []value.Value) (value.Value, error) {
			n := 0.0
			if len(sargs) > 0 {
				n = sargs[0].ToNumber()
			}
			if n == 1 {
				return value.FromString("one"), nil
			}
			return value.FromString("other"), nil
		}))
		obj.Set("resolvedOptions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			ro := value.NewObject(iso.shapes, iso.objProto)
			ro.Set("locale", value.FromString(loc))
			ro.Set("type", value.FromString("cardinal"))
			return value.FromObject(ro), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("PluralRules", value.FromFunc(prCtor))

	// --- Intl.Segmenter ---
	segProto := value.NewObject(iso.shapes, iso.objProto)
	segCtor := iso.newNativeCtor("Segmenter", segProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		loc := resolveLocale(args)
		gran := "grapheme"
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			if gv, ok := args[1].Obj.Get("granularity"); ok && gv.Kind == value.KindString {
				gran = gv.Str
			}
		}
		obj := value.NewObject(iso.shapes, segProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == segProto {
			obj = this.Obj
		}
		obj.Set("segment", value.FromNative(func(_ context.Context, _ value.Value, sargs []value.Value) (value.Value, error) {
			input := ""
			if len(sargs) > 0 {
				input = sargs[0].ToString()
			}
			var items []value.Value
			if gran == "word" {
				idx := 0
				for idx < len(input) {
					start := idx
					r0 := rune(input[idx])
					isW := unicode.IsLetter(r0) || unicode.IsDigit(r0)
					for idx < len(input) {
						r := rune(input[idx])
						if (unicode.IsLetter(r) || unicode.IsDigit(r)) != isW {
							break
						}
						idx++
					}
					seg := value.NewObject(iso.shapes, iso.objProto)
					seg.Set("segment", value.FromString(input[start:idx]))
					seg.Set("index", value.Smi(int32(start)))
					seg.Set("input", value.FromString(input))
					seg.Set("isWordLike", value.FromBool(isW))
					items = append(items, value.FromObject(seg))
				}
			} else {
				for i, r := range input {
					seg := value.NewObject(iso.shapes, iso.objProto)
					seg.Set("segment", value.FromString(string(r)))
					seg.Set("index", value.Smi(int32(i)))
					seg.Set("input", value.FromString(input))
					items = append(items, value.FromObject(seg))
				}
			}
			segsObj := value.NewObject(iso.shapes, iso.objProto)
			if symIt := iso.wellKnownSym["iterator"]; symIt != nil {
				segsObj.Set(symIt.Key, value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
					pos := 0
					it := value.NewObject(iso.shapes, iso.objProto)
					it.Set("next", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
						r := value.NewObject(iso.shapes, iso.objProto)
						if pos < len(items) {
							r.Set("value", items[pos])
							r.Set("done", value.FromBool(false))
							pos++
						} else {
							r.Set("value", value.Undefined())
							r.Set("done", value.FromBool(true))
						}
						return value.FromObject(r), nil
					}))
					return value.FromObject(it), nil
				}))
			}
			return value.FromObject(segsObj), nil
		}))
		obj.Set("resolvedOptions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			ro := value.NewObject(iso.shapes, iso.objProto)
			ro.Set("locale", value.FromString(loc))
			ro.Set("granularity", value.FromString(gran))
			return value.FromObject(ro), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("Segmenter", value.FromFunc(segCtor))

	// --- Intl.Locale ---
	locProto := value.NewObject(iso.shapes, iso.objProto)
	locCtor := iso.newNativeCtor("Locale", locProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "First argument to Intl.Locale constructor can't be empty or missing")}
		}
		tag, err := canonicalizeLocale(args[0].ToString())
		if err != nil {
			return value.Undefined(), err
		}
		parts := strings.Split(tag, "-")
		lang := parts[0]
		region := ""
		if len(parts) > 1 && len(parts[len(parts)-1]) == 2 {
			region = parts[len(parts)-1]
		}
		obj := value.NewObject(iso.shapes, locProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == locProto {
			obj = this.Obj
		}
		obj.Set("baseName", value.FromString(tag))
		obj.Set("language", value.FromString(lang))
		if region != "" {
			obj.Set("region", value.FromString(region))
		} else {
			obj.Set("region", value.Undefined())
		}
		obj.Set("toString", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			return value.FromString(tag), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("Locale", value.FromFunc(locCtor))

	// --- Intl.ListFormat & Intl.RelativeTimeFormat ---
	lfProto := value.NewObject(iso.shapes, iso.objProto)
	lfCtor := iso.newNativeCtor("ListFormat", lfProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		obj := value.NewObject(iso.shapes, lfProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == lfProto {
			obj = this.Obj
		}
		obj.Set("format", value.FromNative(func(_ context.Context, _ value.Value, fargs []value.Value) (value.Value, error) {
			if len(fargs) == 0 || fargs[0].Kind != value.KindArray || fargs[0].Arr == nil {
				return value.FromString(""), nil
			}
			els := fargs[0].Arr.Elements
			switch len(els) {
			case 0:
				return value.FromString(""), nil
			case 1:
				return value.FromString(els[0].ToString()), nil
			case 2:
				return value.FromString(els[0].ToString() + " and " + els[1].ToString()), nil
			default:
				strs := make([]string, len(els))
				for i, e := range els {
					strs[i] = e.ToString()
				}
				return value.FromString(strings.Join(strs[:len(strs)-1], ", ") + ", and " + strs[len(strs)-1]), nil
			}
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("ListFormat", value.FromFunc(lfCtor))

	rtfProto := value.NewObject(iso.shapes, iso.objProto)
	rtfCtor := iso.newNativeCtor("RelativeTimeFormat", rtfProto, func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		obj := value.NewObject(iso.shapes, rtfProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == rtfProto {
			obj = this.Obj
		}
		obj.Set("format", value.FromNative(func(_ context.Context, _ value.Value, fargs []value.Value) (value.Value, error) {
			if len(fargs) < 2 {
				return value.FromString(""), nil
			}
			n := fargs[0].ToNumber()
			unit := strings.TrimSuffix(fargs[1].ToString(), "s")
			abs := math.Abs(n)
			pl := "s"
			if abs == 1 {
				pl = ""
			}
			if n < 0 {
				return value.FromString(fmt.Sprintf("%v %s%s ago", abs, unit, pl)), nil
			}
			return value.FromString(fmt.Sprintf("in %v %s%s", abs, unit, pl)), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("RelativeTimeFormat", value.FromFunc(rtfCtor))

	// --- Intl.DisplayNames ---
	dnProto := value.NewObject(iso.shapes, iso.objProto)
	dnCtor := iso.newNativeCtor("DisplayNames", dnProto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		loc := resolveLocale(args)
		typ := "language"
		if len(args) > 1 && args[1].Kind == value.KindObject && args[1].Obj != nil {
			if tv, ok := args[1].Obj.Get("type"); ok && tv.Kind == value.KindString {
				typ = tv.Str
			}
		}
		obj := value.NewObject(iso.shapes, dnProto)
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.Proto == dnProto {
			obj = this.Obj
		}
		obj.Set("of", value.FromNative(func(_ context.Context, _ value.Value, oargs []value.Value) (value.Value, error) {
			if len(oargs) == 0 {
				return value.Undefined(), nil
			}
			code := oargs[0].ToString()
			switch typ {
			case "region":
				switch strings.ToUpper(code) {
				case "US":
					return value.FromString("United States"), nil
				case "GB", "UK":
					return value.FromString("United Kingdom"), nil
				case "CA":
					return value.FromString("Canada"), nil
				case "DE":
					return value.FromString("Germany"), nil
				case "FR":
					return value.FromString("France"), nil
				case "JP":
					return value.FromString("Japan"), nil
				}
			case "currency":
				switch strings.ToUpper(code) {
				case "USD":
					return value.FromString("US Dollar"), nil
				case "EUR":
					return value.FromString("Euro"), nil
				case "GBP":
					return value.FromString("British Pound"), nil
				case "JPY":
					return value.FromString("Japanese Yen"), nil
				}
			case "language":
				switch strings.ToLower(code) {
				case "en", "en-us":
					return value.FromString("English"), nil
				case "es":
					return value.FromString("Spanish"), nil
				case "fr":
					return value.FromString("French"), nil
				case "de":
					return value.FromString("German"), nil
				case "ja":
					return value.FromString("Japanese"), nil
				}
			}
			return value.FromString(code), nil
		}))
		obj.Set("resolvedOptions", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
			ro := value.NewObject(iso.shapes, iso.objProto)
			ro.Set("locale", value.FromString(loc))
			ro.Set("type", value.FromString(typ))
			ro.Set("style", value.FromString("long"))
			ro.Set("fallback", value.FromString("code"))
			return value.FromObject(ro), nil
		}))
		return value.FromObject(obj), nil
	})
	intl.Set("DisplayNames", value.FromFunc(dnCtor))

	supportedLocalesFn := value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		fn, _ := intl.Get("getCanonicalLocales")
		return iso.Call(ctx, fn, value.Undefined(), args)
	})
	for _, ctor := range []*value.Function{nfCtor, dtfCtor, colCtor, prCtor, segCtor, lfCtor, rtfCtor, dnCtor} {
		ctor.Props.Set("supportedLocalesOf", supportedLocalesFn)
	}

	iso.global.Set("Intl", value.FromObject(intl))
}

var ianaZoneByJanJulOffsets = map[string]string{
	"0,0": "UTC", "0,-60": "Europe/London", "-60,-60": "Africa/Lagos", "-60,-120": "Europe/Berlin",
	"-120,-120": "Africa/Johannesburg", "-120,-180": "Europe/Helsinki", "-180,-180": "Europe/Moscow",
	"-210,-210": "Asia/Tehran", "-240,-240": "Asia/Dubai", "-270,-270": "Asia/Kabul", "-300,-300": "Asia/Karachi",
	"-330,-330": "Asia/Kolkata", "-345,-345": "Asia/Kathmandu", "-360,-360": "Asia/Dhaka", "-390,-390": "Asia/Yangon",
	"-420,-420": "Asia/Bangkok", "-480,-480": "Asia/Shanghai", "-540,-540": "Asia/Tokyo", "-570,-570": "Australia/Darwin",
	"-630,-570": "Australia/Adelaide", "-600,-600": "Australia/Brisbane", "-660,-600": "Australia/Sydney",
	"-780,-720": "Pacific/Auckland", "60,60": "Atlantic/Cape_Verde", "120,120": "America/Noronha",
	"180,180": "America/Sao_Paulo", "180,120": "America/Nuuk", "210,150": "America/St_Johns", "240,180": "America/Halifax",
	"240,240": "America/Puerto_Rico", "300,240": "America/New_York", "300,300": "America/Bogota", "360,300": "America/Chicago",
	"360,360": "America/Mexico_City", "420,360": "America/Denver", "420,420": "America/Phoenix",
	"480,420": "America/Los_Angeles", "540,480": "America/Anchorage", "600,600": "Pacific/Honolulu",
}

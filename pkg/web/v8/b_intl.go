package v8

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Intl formats for English only: other locales are accepted and resolve to
// themselves when they are well formed, but their text is English.

func isAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i] | 32; c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func isAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c|32 < 'a' || c|32 > 'z') {
			return false
		}
	}
	return true
}

func isDigits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// localeTag is a parsed Unicode locale identifier.
type localeTag struct {
	lang, script, region string
	variants             []string
	ext                  []string    // other extensions, "t-..." and so on
	u                    [][2]string // keywords
	attrs                []string
	private              string
}

var langAliases = map[string]string{"iw": "he", "in": "id", "ji": "yi", "jw": "jv", "mo": "ro", "tl": "fil", "sh": "sr-Latn", "no": "no", "cmn": "zh", "eng": "en", "fra": "fr", "deu": "de", "spa": "es"}

func parseLocale(s string) (t localeTag, ok bool) {
	p := strings.Split(strings.ToLower(s), "-")
	for _, x := range p {
		if len(x) < 1 || len(x) > 8 || !isAlnum(x) {
			return t, false
		}
	}
	if !isAlpha(p[0]) || len(p[0]) < 2 || len(p[0]) == 4 {
		return t, false
	}
	t.lang = p[0]
	if a, ok := langAliases[t.lang]; ok {
		l, sc, _ := strings.Cut(a, "-")
		t.lang, t.script = l, sc
	}
	p = p[1:]
	if len(p) > 0 && len(p[0]) == 4 && isAlpha(p[0]) {
		t.script = strings.ToUpper(p[0][:1]) + p[0][1:]
		p = p[1:]
	}
	if len(p) > 0 && (len(p[0]) == 2 && isAlpha(p[0]) || len(p[0]) == 3 && isDigits(p[0])) {
		t.region = strings.ToUpper(p[0])
		if t.region == "DD" {
			t.region = "DE"
		}
		p = p[1:]
	}
	for len(p) > 0 && (len(p[0]) >= 5 || len(p[0]) == 4 && p[0][0] >= '0' && p[0][0] <= '9') {
		if slices.Contains(t.variants, p[0]) {
			return t, false
		}
		t.variants = append(t.variants, p[0])
		p = p[1:]
	}
	slices.Sort(t.variants)
	seen := map[string]bool{}
	for len(p) > 0 {
		k := p[0]
		p = p[1:]
		if len(k) != 1 || seen[k] {
			return t, false
		}
		seen[k] = true
		n := 0
		for n < len(p) && (len(p[n]) > 1 || k == "x") {
			n++
		}
		if n == 0 {
			return t, false
		}
		sub := p[:n]
		p = p[n:]
		switch k {
		case "x":
			t.private = strings.Join(sub, "-")
		case "u":
			for len(sub) > 0 && len(sub[0]) > 2 {
				t.attrs = append(t.attrs, sub[0])
				sub = sub[1:]
			}
			for len(sub) > 0 {
				key := sub[0]
				sub = sub[1:]
				var val []string
				for len(sub) > 0 && len(sub[0]) > 2 {
					val = append(val, sub[0])
					sub = sub[1:]
				}
				v := strings.Join(val, "-")
				if v == "true" || v == "yes" && strings.HasPrefix(key, "k") {
					v = ""
				}
				if key == "ca" && v == "gregorian" {
					v = "gregory"
				}
				if !slices.ContainsFunc(t.u, func(x [2]string) bool { return x[0] == key }) {
					t.u = append(t.u, [2]string{key, v})
				}
			}
			slices.SortFunc(t.u, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
		default:
			t.ext = append(t.ext, k+"-"+strings.Join(sub, "-"))
		}
	}
	slices.Sort(t.ext)
	return t, true
}

func (t localeTag) base() string {
	s := t.lang
	if t.script != "" {
		s += "-" + t.script
	}
	if t.region != "" {
		s += "-" + t.region
	}
	for _, v := range t.variants {
		s += "-" + v
	}
	return s
}

func (t localeTag) get(key string) (string, bool) {
	for _, x := range t.u {
		if x[0] == key {
			return x[1], true
		}
	}
	return "", false
}

func (t *localeTag) set(key, val string) {
	for i := range t.u {
		if t.u[i][0] == key {
			t.u[i][1] = val
			return
		}
	}
	t.u = append(t.u, [2]string{key, val})
	slices.SortFunc(t.u, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
}

func (t localeTag) String() string {
	ext := slices.Clone(t.ext)
	if len(t.u)+len(t.attrs) > 0 {
		u := "u"
		for _, a := range t.attrs {
			u += "-" + a
		}
		for _, x := range t.u {
			if u += "-" + x[0]; x[1] != "" {
				u += "-" + x[1]
			}
		}
		ext = append(ext, u)
		slices.Sort(ext)
	}
	s := t.base()
	for _, e := range ext {
		s += "-" + e
	}
	if t.private != "" {
		s += "-x-" + t.private
	}
	return s
}

const defaultLocale = "en-US"

type localeData struct{ tag localeTag }

// localeList implements CanonicalizeLocaleList.
func (iso *Isolate) localeList(ctx Ctx, v V) ([]string, error) {
	if v.Kind == kindUndef {
		return nil, nil
	}
	var out []string
	add := func(x V) error {
		s := ""
		if x.Kind == value.KindObject {
			if l, ok := x.Obj().Data.(*localeData); ok {
				s = l.tag.String()
			}
		}
		if s == "" {
			if x.Kind != value.KindString && !x.IsObject() {
				return iso.typeError("Incorrect locale information provided")
			}
			var err error
			if s, err = ignition.ToStr(ctx, iso, x); err != nil {
				return err
			}
		}
		t, ok := parseLocale(s)
		if !ok {
			return iso.throw("RangeError", "Incorrect locale information provided")
		}
		if c := t.String(); !slices.Contains(out, c) {
			out = append(out, c)
		}
		return nil
	}
	if v.Kind == value.KindString {
		return out, add(v)
	}
	if v.Kind == value.KindObject {
		if _, ok := v.Obj().Data.(*localeData); ok {
			return out, add(v)
		}
	}
	o, err := ignition.ToObj(iso, v)
	if err != nil {
		return nil, err
	}
	n, err := ignition.LengthOf(ctx, iso, o)
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		x, ok, err := iso.elem(ctx, o, i)
		if err != nil {
			return nil, err
		}
		if ok {
			if err := add(x); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// availableLangs are the languages that resolve to themselves.
var availableLangs = strings.Fields("af am ar as az be bg bn bs ca cs cy da de el en es et eu fa fi fil fr ga gl gu he hi hr hu hy id is it ja ka kk km kn ko ky lo lt lv mk ml mn mr ms my nb ne nl no or pa pl ps pt ro ru sd si sk sl sq sr sv sw ta te th tk tr uk ur uz vi yo zh zu")

func (iso *Isolate) resolveLocale(ctx Ctx, v V) (localeTag, error) {
	l, err := iso.localeList(ctx, v)
	for _, s := range l {
		if t, _ := parseLocale(s); slices.Contains(availableLangs, t.lang) {
			return t, err
		}
	}
	t, _ := parseLocale(defaultLocale)
	return t, err
}

func (iso *Isolate) caseLocale(ctx Ctx, v V) (string, error) {
	l, err := iso.localeList(ctx, v)
	if err != nil || len(l) == 0 {
		return "en", err
	}
	t, _ := parseLocale(l[0])
	return t.lang, nil
}

// options reads the options bag of an Intl constructor.
type options struct {
	iso *Isolate
	ctx Ctx
	o   V
	err error
}

func (o *options) raw(key string) V {
	if o.err != nil || o.o.Kind == kindUndef {
		return V{}
	}
	var v V
	v, o.err = ignition.GetV(o.ctx, o.iso, o.o, key)
	return v
}

func (o *options) str(key, def string, vals ...string) string {
	v := o.raw(key)
	if v.Kind == kindUndef || o.err != nil {
		return def
	}
	var s string
	if s, o.err = ignition.ToStr(o.ctx, o.iso, v); o.err != nil {
		return def
	}
	if len(vals) > 0 && !slices.Contains(vals, s) {
		o.err = o.iso.throw("RangeError", "Value %s out of range for Intl options property %s", s, key)
	}
	return s
}

func (o *options) boolean(key string) (val, ok bool) {
	v := o.raw(key)
	return v.Truthy(), v.Kind != kindUndef
}

func (o *options) num(key string, lo, hi, def int) int {
	return o.checkNum(o.raw(key), key, lo, hi, def)
}

func (o *options) checkNum(v V, key string, lo, hi, def int) int {
	if v.Kind == kindUndef || o.err != nil {
		return def
	}
	var f float64
	if f, o.err = ignition.ToNumber(o.ctx, o.iso, v); o.err != nil {
		return def
	}
	if !(f >= float64(lo) && f <= float64(hi)) {
		o.err = o.iso.throw("RangeError", "%s value is out of range.", key)
		return def
	}
	return int(f)
}

func (iso *Isolate) getOptions(ctx Ctx, v V, coerce bool) (*options, error) {
	o := &options{iso: iso, ctx: ctx, o: v}
	if v.Kind != kindUndef && !v.IsObject() {
		if !coerce {
			return nil, iso.typeError("Incorrect options information provided")
		}
		var err error
		if o.o, err = ignition.ToObj(iso, v); err != nil {
			return nil, err
		}
	}
	return o, nil
}

func validType(s string) bool {
	for _, p := range strings.Split(s, "-") {
		if len(p) < 3 || len(p) > 8 || !isAlnum(p) {
			return false
		}
	}
	return true
}

type part struct{ typ, val string }

func joinPartList(l []part) string {
	s := ""
	for _, p := range l {
		s += p.val
	}
	return s
}

func (iso *Isolate) partsArray(l []part, extra func(o *value.Object, i int)) V {
	out := make([]V, len(l))
	for i, p := range l {
		o := iso.newObj(iso.objProto)
		o.Set("type", str(p.typ))
		o.Set("value", str(p.val))
		if extra != nil {
			extra(o, i)
		}
		out[i] = value.FromObject(o)
	}
	return iso.array(out)
}

// --- Numbers ---

type numFormat struct {
	loc                                              localeTag
	style, currency, display, sign, unit, unitDisp   string
	notation, compact, nu, rounding, zeros, grouping string
	minInt, minFrac, maxFrac, minSig, maxSig         int
	increment                                        int
	priority                                         string
	bound                                            V
}

var currencyDigits = map[string]int{"JPY": 0, "KRW": 0, "VND": 0, "CLP": 0, "ISK": 0, "XAF": 0, "XOF": 0, "XPF": 0, "PYG": 0, "UGX": 0, "RWF": 0, "KMF": 0, "GNF": 0, "DJF": 0, "BIF": 0, "VUV": 0, "BHD": 3, "KWD": 3, "OMR": 3, "JOD": 3, "TND": 3, "LYD": 3, "IQD": 3}

var currencySymbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "INR": "₹", "CNY": "CN¥", "KRW": "₩", "BRL": "R$", "CAD": "CA$", "AUD": "A$", "MXN": "MX$", "NZD": "NZ$", "HKD": "HK$", "ILS": "₪", "VND": "₫", "TWD": "NT$", "XAF": "FCFA", "XOF": "F\u202fCFA", "XPF": "CFPF", "PHP": "₱"}

var currencyNames = map[string]string{"USD": "US dollars", "EUR": "euros", "GBP": "British pounds", "JPY": "Japanese yen", "INR": "Indian rupees", "CNY": "Chinese yuan", "CAD": "Canadian dollars", "AUD": "Australian dollars", "MXN": "Mexican pesos", "BRL": "Brazilian reals", "KRW": "South Korean won", "CHF": "Swiss francs"}

var units = map[string][3]string{ // short, narrow, long
	"acre": {" ac", "ac", " acres"}, "bit": {" bit", "bit", " bits"}, "byte": {" byte", "B", " bytes"}, "celsius": {"°C", "°C", " degrees Celsius"},
	"centimeter": {" cm", "cm", " centimeters"}, "day": {" days", "d", " days"}, "degree": {" deg", "°", " degrees"}, "fahrenheit": {"°F", "°", " degrees Fahrenheit"},
	"fluid-ounce": {" fl oz", "fl oz", " fluid ounces"}, "foot": {" ft", "′", " feet"}, "gallon": {" gal", "gal", " gallons"}, "gigabit": {" Gb", "Gb", " gigabits"},
	"gigabyte": {" GB", "GB", " gigabytes"}, "gram": {" g", "g", " grams"}, "hectare": {" ha", "ha", " hectares"}, "hour": {" hr", "h", " hours"}, "inch": {" in", "″", " inches"},
	"kilobit": {" kb", "kb", " kilobits"}, "kilobyte": {" kB", "kB", " kilobytes"}, "kilogram": {" kg", "kg", " kilograms"}, "kilometer": {" km", "km", " kilometers"},
	"liter": {" L", "L", " liters"}, "megabit": {" Mb", "Mb", " megabits"}, "megabyte": {" MB", "MB", " megabytes"}, "meter": {" m", "m", " meters"}, "microsecond": {" μs", "μs", " microseconds"},
	"mile": {" mi", "mi", " miles"}, "mile-scandinavian": {" smi", "smi", " mile-scandinavian"}, "milliliter": {" mL", "mL", " milliliters"}, "millimeter": {" mm", "mm", " millimeters"},
	"millisecond": {" ms", "ms", " milliseconds"}, "minute": {" min", "m", " minutes"}, "month": {" mths", "m", " months"}, "nanosecond": {" ns", "ns", " nanoseconds"},
	"ounce": {" oz", "oz", " ounces"}, "percent": {"%", "%", " percent"}, "petabyte": {" PB", "PB", " petabytes"}, "pound": {" lb", "#", " pounds"}, "second": {" sec", "s", " seconds"},
	"stone": {" st", "st", " stones"}, "terabit": {" Tb", "Tb", " terabits"}, "terabyte": {" TB", "TB", " terabytes"}, "week": {" wks", "w", " weeks"}, "yard": {" yd", "yd", " yards"}, "year": {" yrs", "y", " years"},
}

func unitText(u, disp string, one bool) string {
	x := units[u]
	switch disp {
	case "narrow":
		return x[1]
	case "long":
		if one {
			switch u {
			case "foot":
				return " foot"
			case "inch":
				return " inch"
			case "celsius":
				return " degree Celsius"
			case "fahrenheit":
				return " degree Fahrenheit"
			case "percent":
				return " percent"
			}
			return strings.TrimSuffix(x[2], "s")
		}
		return x[2]
	}
	if one {
		return strings.TrimSuffix(x[0], "s")
	}
	return x[0]
}

func (iso *Isolate) newNumFormat(ctx Ctx, locales, opts V) (*numFormat, error) {
	t, err := iso.resolveLocale(ctx, locales)
	if err != nil {
		return nil, err
	}
	o, err := iso.getOptions(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	f := &numFormat{loc: t, nu: "latn"}
	o.str("localeMatcher", "", "lookup", "best fit")
	if nu := o.str("numberingSystem", ""); nu != "" && o.err == nil && !validType(nu) {
		return nil, iso.throw("RangeError", "Invalid numberingSystem : %s", nu)
	}
	f.style = o.str("style", "decimal", "decimal", "percent", "currency", "unit")
	f.currency = o.str("currency", "")
	if o.err == nil && f.currency != "" && (len(f.currency) != 3 || !isAlpha(f.currency)) {
		return nil, iso.throw("RangeError", "Invalid currency code : %s", f.currency)
	}
	if o.err == nil && f.currency == "" && f.style == "currency" {
		return nil, iso.typeError("Currency code is required with currency style.")
	}
	f.currency = strings.ToUpper(f.currency)
	f.display = o.str("currencyDisplay", "symbol", "code", "symbol", "narrowSymbol", "name")
	cs := o.str("currencySign", "standard", "standard", "accounting")
	f.unit = o.str("unit", "")
	if o.err == nil && f.unit != "" {
		a, b, _ := strings.Cut(f.unit, "-per-")
		_, ok := units[a]
		if _, ok2 := units[b]; !ok || b != "" && !ok2 {
			return nil, iso.throw("RangeError", "Invalid unit argument for Intl.NumberFormat() '%s'", f.unit)
		}
	}
	if o.err == nil && f.unit == "" && f.style == "unit" {
		return nil, iso.typeError("Required option \"unit\" must not be undefined")
	}
	f.unitDisp = o.str("unitDisplay", "short", "short", "narrow", "long")
	f.notation = o.str("notation", "standard", "standard", "scientific", "engineering", "compact")
	lo, hi := 0, 3
	switch f.style {
	case "currency":
		lo = 2
		if d, ok := currencyDigits[f.currency]; ok {
			lo = d
		}
		hi = lo
		if f.notation != "standard" {
			lo, hi = 0, 0
		}
	case "percent":
		hi = 0
	}
	if f.notation == "compact" {
		lo, hi = 0, 0
	}
	f.readDigits(o, lo, hi)
	f.compact = o.str("compactDisplay", "short", "short", "long")
	f.grouping = "auto"
	if f.notation == "compact" {
		f.grouping = "min2"
	}
	if g := o.raw("useGrouping"); g.Kind != kindUndef && o.err == nil {
		switch {
		case g.Kind == value.KindBool && g.Bool:
			f.grouping = "always"
		case !g.Truthy():
			f.grouping = "false"
		default:
			var s string
			if s, o.err = ignition.ToStr(ctx, iso, g); o.err == nil {
				switch s {
				case "true", "false":
				case "min2", "auto", "always":
					f.grouping = s
				default:
					return nil, iso.throw("RangeError", "Value %s out of range for Intl.NumberFormat options property useGrouping", s)
				}
			}
		}
	}
	f.sign = o.str("signDisplay", "auto", "auto", "never", "always", "exceptZero", "negative")
	if cs == "accounting" && f.style == "currency" {
		f.sign += " accounting"
	}
	return f, o.err
}

func (f *numFormat) readDigits(o *options, defMin, defMax int) {
	f.minInt = o.num("minimumIntegerDigits", 1, 21, 1)
	mnfd, mxfd := o.raw("minimumFractionDigits"), o.raw("maximumFractionDigits")
	mnsd, mxsd := o.raw("minimumSignificantDigits"), o.raw("maximumSignificantDigits")
	f.increment = o.num("roundingIncrement", 1, 5000, 1)
	f.rounding = o.str("roundingMode", "halfExpand", "ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfExpand", "halfTrunc", "halfEven")
	f.priority = o.str("roundingPriority", "auto", "auto", "morePrecision", "lessPrecision")
	f.zeros = o.str("trailingZeroDisplay", "auto", "auto", "stripIfInteger")
	if o.err != nil {
		return
	}
	if !slices.Contains([]int{1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000, 2000, 2500, 5000}, f.increment) {
		o.err = o.iso.throw("RangeError", "roundingIncrement value is out of range.")
		return
	}
	if mnsd.Kind != kindUndef || mxsd.Kind != kindUndef {
		f.minSig = o.checkNum(mnsd, "minimumSignificantDigits", 1, 21, 1)
		f.maxSig = o.checkNum(mxsd, "maximumSignificantDigits", f.minSig, 21, 21)
		if f.priority == "auto" {
			f.minFrac, f.maxFrac = defMin, defMax
			return
		}
	}
	lo := o.checkNum(mnfd, "minimumFractionDigits", 0, 100, -1)
	hi := o.checkNum(mxfd, "maximumFractionDigits", 0, 100, -1)
	switch {
	case lo < 0 && hi < 0:
		lo, hi = defMin, defMax
		if f.notation == "compact" && f.maxSig == 0 {
			f.minSig, f.maxSig, f.priority = 1, 2, "morePrecision"
		}
	case lo < 0:
		lo = min(defMin, hi)
	case hi < 0:
		hi = max(defMax, lo)
	case lo > hi && o.err == nil:
		o.err = o.iso.throw("RangeError", "maximumFractionDigits value is out of range.")
	}
	f.minFrac, f.maxFrac = lo, hi
}

// roundDecimal rounds a decimal string (digits with the point after n of
// them) to keep digits.
func roundDecimal(d string, n, keep int, neg bool, mode string) (string, int) {
	if keep >= len(d) {
		return d, n
	}
	if keep < 0 {
		d = strings.Repeat("0", -keep) + d
		n -= keep
		keep = 0
	}
	rest := d[keep:]
	zero := strings.Trim(rest, "0") == ""
	half := 0 // rest compared with one half
	switch {
	case rest[0] > '5' || rest[0] == '5' && strings.Trim(rest[1:], "0") != "":
		half = 1
	case rest[0] < '5':
		half = -1
	}
	odd := keep > 0 && (d[keep-1]-'0')&1 == 1
	up := false
	switch mode {
	case "ceil":
		up = !neg && !zero
	case "floor":
		up = neg && !zero
	case "expand":
		up = !zero
	case "halfCeil":
		up = half > 0 || half == 0 && !neg
	case "halfFloor":
		up = half > 0 || half == 0 && neg
	case "halfExpand":
		up = half >= 0
	case "halfTrunc":
		up = half > 0
	case "halfEven":
		up = half > 0 || half == 0 && odd
	}
	b := []byte(d[:keep])
	if up {
		i := keep - 1
		for ; i >= 0 && b[i] == '9'; i-- {
			b[i] = '0'
		}
		if i >= 0 {
			b[i]++
		} else {
			b = append([]byte{'1'}, b...)
			n++
		}
	}
	return string(b), n
}

// decimal returns the digits of v and where the point is among them.
func decimal(v V) (d string, n int, neg bool) {
	if v.Kind == value.KindBigInt {
		s := v.Big().String()
		neg = v.Big().Sign() < 0
		s = strings.TrimPrefix(s, "-")
		return s, len(s), neg
	}
	f := v.ToNumber()
	neg = math.Signbit(f)
	s := strconv.FormatFloat(math.Abs(f), 'e', -1, 64)
	m, e, _ := strings.Cut(s, "e")
	n, _ = strconv.Atoi(e)
	return strings.Replace(m, ".", "", 1), n + 1, neg
}

// digits rounds and pads a number: it returns its integer and fraction.
func (f *numFormat) digits(d string, n int, neg bool) (string, string) {
	d = strings.TrimLeft(d, "0")
	if d == "" {
		n = 0
	} else {
		full, fn := decimalTrim(d, n)
		d, n = full, fn
	}
	bySig, byFrac := false, false
	switch {
	case f.maxSig == 0:
		byFrac = true
	case f.priority == "auto":
		bySig = true
	default:
		sig, frac := f.maxSig-n, f.maxFrac // decimals each keeps
		bySig = sig > frac == (f.priority == "morePrecision")
		byFrac = !bySig
	}
	minFrac := f.minFrac
	if byFrac {
		d, n = roundDecimal(d, n, n+f.maxFrac, neg, f.rounding)
	} else {
		d, n = roundDecimal(d, n, f.maxSig, neg, f.rounding)
		minFrac = max(f.minSig-max(n, 1), 0)
		if n <= 0 && d != "" {
			minFrac = f.minSig - n
		}
	}
	ip, fp := "", ""
	switch {
	case n <= 0:
		fp = strings.Repeat("0", -n) + d
		if d == "" {
			fp = ""
		}
	case n >= len(d):
		ip = d + strings.Repeat("0", n-len(d))
	default:
		ip, fp = d[:n], d[n:]
	}
	fp = strings.TrimRight(fp, "0")
	if len(fp) < minFrac && !(f.zeros == "stripIfInteger" && fp == "") {
		fp += strings.Repeat("0", minFrac-len(fp))
	}
	ip = strings.TrimLeft(ip, "0")
	if len(ip) < f.minInt {
		ip = strings.Repeat("0", f.minInt-len(ip)) + ip
	}
	return ip, fp
}

func decimalTrim(d string, n int) (string, int) { return d, n }

func group(ip string, mode string) []part {
	if mode == "false" || len(ip) <= 3 || mode == "min2" && len(ip) < 5 {
		return []part{{"integer", ip}}
	}
	var l []part
	k := len(ip) % 3
	if k > 0 {
		l = append(l, part{"integer", ip[:k]})
	}
	for ; k < len(ip); k += 3 {
		if len(l) > 0 {
			l = append(l, part{"group", ","})
		}
		l = append(l, part{"integer", ip[k : k+3]})
	}
	return l
}

func (f *numFormat) parts(v V) []part {
	var body []part
	neg, zero, one := false, false, false
	x := 0.0
	if v.Kind != value.KindBigInt {
		x = v.ToNumber()
	}
	exp := 0
	compact := ""
	switch {
	case x != x:
		body = []part{{"nan", "NaN"}}
	case math.IsInf(x, 0):
		neg = x < 0
		body = []part{{"infinity", "∞"}}
	default:
		d, n, ng := decimal(v)
		neg = ng
		zero = strings.Trim(d, "0") == ""
		if f.style == "percent" {
			n += 2
		}
		shift := 0
		if !zero {
			switch f.notation {
			case "scientific":
				shift = n - 1
			case "engineering":
				shift = int(math.Floor(float64(n-1)/3)) * 3
			case "compact":
				shift = min(max((n-1)/3*3, 0), 12)
			}
		}
		ip, fp := f.digits(d, n-shift, neg)
		if f.notation == "compact" && len(ip) > 3 && shift < 12 && !zero {
			shift += 3
			ip, fp = f.digits(d, n-shift, neg)
		}
		exp = shift
		if f.notation == "compact" && shift > 0 {
			compact = map[int]string{3: "K", 6: "M", 9: "B", 12: "T"}[shift]
			if f.compact == "long" {
				compact = map[int]string{3: "thousand", 6: "million", 9: "billion", 12: "trillion"}[shift]
			}
		}
		zero = strings.Trim(ip+fp, "0") == ""
		one = ip == "1" && fp == ""
		body = group(ip, f.grouping)
		if fp != "" {
			body = append(body, part{"decimal", "."}, part{"fraction", fp})
		}
		if f.notation == "scientific" || f.notation == "engineering" {
			body = append(body, part{"exponentSeparator", "E"})
			if exp < 0 {
				body = append(body, part{"exponentMinusSign", "-"})
				exp = -exp
			}
			body = append(body, part{"exponentInteger", strconv.Itoa(exp)})
		}
		if compact != "" {
			if f.compact == "long" {
				body = append(body, part{"literal", " "})
			}
			body = append(body, part{"compact", compact})
		}
	}
	mode, acc := strings.CutSuffix(f.sign, " accounting")
	sign := ""
	switch mode {
	case "auto":
		if neg {
			sign = "-"
		}
	case "always":
		if sign = "+"; neg {
			sign = "-"
		}
	case "exceptZero":
		if !zero && x == x {
			if sign = "+"; neg {
				sign = "-"
			}
		}
	case "negative":
		if neg && !zero {
			sign = "-"
		}
	}
	var l []part
	paren := acc && sign == "-"
	switch {
	case paren:
		l = append(l, part{"literal", "("})
	case sign == "-":
		l = append(l, part{"minusSign", "-"})
	case sign == "+":
		l = append(l, part{"plusSign", "+"})
	}
	switch f.style {
	case "currency":
		sym := f.currency
		switch f.display {
		case "symbol", "narrowSymbol":
			if s := currencySymbols[f.currency]; s != "" {
				sym = s
				if f.display == "narrowSymbol" {
					sym = strings.TrimLeft(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
				}
			}
		case "name":
			sym = f.currency
			if s := currencyNames[f.currency]; s != "" {
				sym = s
				if one {
					sym = strings.TrimSuffix(s, "s")
				}
			}
			l = append(append(l, body...), part{"literal", " "}, part{"currency", sym})
			return l
		}
		l = append(l, part{"currency", sym})
		if unicode.IsLetter(rune(sym[len(sym)-1])) {
			l = append(l, part{"literal", "\u00a0"})
		}
		l = append(l, body...)
	case "percent":
		l = append(append(l, body...), part{"percentSign", "%"})
	case "unit":
		l = append(l, body...)
		a, b, per := strings.Cut(f.unit, "-per-")
		t := unitText(a, f.unitDisp, one)
		if per {
			switch {
			case f.unit == "mile-per-hour" && f.unitDisp != "long":
				t = " mph"
				if f.unitDisp == "narrow" {
					t = "mph"
				}
			case f.unitDisp == "long":
				t += " per" + unitText(b, "long", true)
			default:
				u := unitText(b, "narrow", true)
				t += "/" + strings.TrimSpace(u)
			}
		}
		if strings.HasPrefix(t, " ") {
			l = append(l, part{"literal", " "})
			t = t[1:]
		}
		typ := "unit"
		if f.unit == "percent" && t == "%" {
			typ = "percentSign"
		}
		l = append(l, part{typ, t})
	default:
		l = append(l, body...)
	}
	if paren {
		l = append(l, part{"literal", ")"})
	}
	return l
}

func (iso *Isolate) formatNumber(ctx Ctx, v, locales, opts V) (V, error) {
	f, err := iso.newNumFormat(ctx, locales, opts)
	if err != nil {
		return V{}, err
	}
	return str(joinPartList(f.parts(v))), nil
}

// intlNumber converts the argument of format, keeping long decimal strings
// as BigInts where possible.
func (iso *Isolate) intlNumber(ctx Ctx, v V) (V, error) {
	x, err := ignition.ToPrimitive(ctx, iso, v, "number")
	if err != nil || x.Kind == value.KindBigInt {
		return x, err
	}
	if x.Kind == value.KindString && len(x.Str) > 15 && isDigits(strings.TrimPrefix(x.Str, "-")) {
		b, _ := new(big.Int).SetString(x.Str, 10)
		return value.FromBigInt(b), nil
	}
	f, err := ignition.ToNumber(ctx, iso, x)
	return num(f), err
}

// --- Dates ---

type dateFormat struct {
	loc                                                                     localeTag
	tz                                                                      string
	zone                                                                    *time.Location
	dateStyle, timeStyle                                                    string
	weekday, era, year, month, day, dayPeriod, hour, minute, second, tzName string
	frac                                                                    int
	h12                                                                     bool
	hc, ca, nu                                                              string
	bound                                                                   V
	plain                                                                   bool // made without any option that names a part of a date
}

func fixedZone(s string) (*time.Location, string, bool) {
	if len(s) < 3 || s[0] != '+' && s[0] != '-' {
		return nil, "", false
	}
	d := strings.Replace(s[1:], ":", "", 1)
	if len(d) != 2 && len(d) != 4 || !isDigits(d) {
		return nil, "", false
	}
	h, _ := strconv.Atoi(d[:2])
	m := 0
	if len(d) == 4 {
		m, _ = strconv.Atoi(d[2:])
	}
	if h > 23 || m > 59 {
		return nil, "", false
	}
	n := h*60 + m
	if s[0] == '-' {
		n = -n
	}
	name := offsetString(n, ":")
	return time.FixedZone("GMT"+name, n*60), name, true
}

// hostZone names the time zone of this computer.
func hostZone() string {
	if n := time.Local.String(); n != "Local" && n != "" {
		return n
	}
	y := time.Now().Year()
	_, a := time.Date(y, 1, 1, 0, 0, 0, 0, time.Local).Zone()
	_, b := time.Date(y, 7, 1, 0, 0, 0, 0, time.Local).Zone()
	if z := zoneByOffsets[[2]int{-a / 60, -b / 60}]; z != "" {
		return z
	}
	return "UTC"
}

var zoneByOffsets = map[[2]int]string{
	{0, 0}: "UTC", {0, -60}: "Europe/London", {-60, -60}: "Africa/Lagos", {-60, -120}: "Europe/Berlin",
	{-120, -120}: "Africa/Johannesburg", {-120, -180}: "Europe/Helsinki", {-180, -180}: "Europe/Moscow",
	{-210, -210}: "Asia/Tehran", {-240, -240}: "Asia/Dubai", {-270, -270}: "Asia/Kabul", {-300, -300}: "Asia/Karachi",
	{-330, -330}: "Asia/Kolkata", {-345, -345}: "Asia/Kathmandu", {-360, -360}: "Asia/Dhaka", {-390, -390}: "Asia/Yangon",
	{-420, -420}: "Asia/Bangkok", {-480, -480}: "Asia/Shanghai", {-540, -540}: "Asia/Tokyo", {-570, -570}: "Australia/Darwin",
	{-630, -570}: "Australia/Adelaide", {-600, -600}: "Australia/Brisbane", {-660, -600}: "Australia/Sydney",
	{-780, -720}: "Pacific/Auckland", {60, 60}: "Atlantic/Cape_Verde", {120, 120}: "America/Noronha",
	{180, 180}: "America/Sao_Paulo", {180, 120}: "America/Nuuk", {210, 150}: "America/St_Johns", {240, 180}: "America/Halifax",
	{240, 240}: "America/Puerto_Rico", {300, 240}: "America/New_York", {300, 300}: "America/Bogota", {360, 300}: "America/Chicago",
	{360, 360}: "America/Mexico_City", {420, 360}: "America/Denver", {420, 420}: "America/Phoenix",
	{480, 420}: "America/Los_Angeles", {540, 480}: "America/Anchorage", {600, 600}: "Pacific/Honolulu",
}

// zoneCase writes a time zone name the way the database does.
func zoneCase(s string) string {
	var b strings.Builder
	up := true
	for _, c := range strings.ToLower(s) {
		if up {
			c = unicode.ToUpper(c)
		}
		up = c == '/' || c == '_' || c == '-'
		b.WriteRune(c)
	}
	return strings.NewReplacer("_Of_", "_of_", "_Es_", "_es_", "-Au-", "-au-", "Etc/Gmt", "Etc/GMT", "_In_", "_in_").Replace(b.String())
}

func (iso *Isolate) newDateFormat(ctx Ctx, locales, opts V, required, defaults string) (*dateFormat, error) {
	t, err := iso.resolveLocale(ctx, locales)
	if err != nil {
		return nil, err
	}
	o, err := iso.getOptions(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	f := &dateFormat{loc: t, ca: "gregory", nu: "latn"}
	o.str("localeMatcher", "", "lookup", "best fit")
	for _, k := range []struct {
		key string
		p   *string
	}{{"calendar", &f.ca}, {"numberingSystem", &f.nu}} {
		if s := o.str(k.key, ""); s != "" && o.err == nil {
			if !validType(s) {
				return nil, iso.throw("RangeError", "Invalid %s : %s", k.key, s)
			}
			if k.key == "calendar" && strings.EqualFold(s, "iso8601") {
				f.ca = "iso8601"
			}
		}
	}
	h12, hasH12 := o.boolean("hour12")
	f.hc = o.str("hourCycle", "", "h11", "h12", "h23", "h24")
	tz := o.raw("timeZone")
	if o.err != nil {
		return nil, o.err
	}
	if tz.Kind == kindUndef {
		f.zone, f.tz = time.Local, hostZone()
	} else {
		s, err := ignition.ToStr(ctx, iso, tz)
		if err != nil {
			return nil, err
		}
		if z, name, ok := fixedZone(s); ok {
			f.zone, f.tz = z, name
		} else if u := strings.ToUpper(s); u == "UTC" || u == "GMT" || u == "ETC/UTC" || u == "ETC/GMT" {
			f.zone, f.tz = time.UTC, "UTC"
		} else if z, err := time.LoadLocation(zoneCase(s)); err == nil && s != "" && u != "LOCAL" {
			f.zone, f.tz = z, zoneCase(s)
		} else if z, err := time.LoadLocation(u); err == nil && s != "" && u != "LOCAL" {
			f.zone, f.tz = z, u
		} else {
			return nil, iso.throw("RangeError", "Invalid time zone specified: %s", s)
		}
	}
	nsl := []string{"narrow", "short", "long"}
	n2 := []string{"2-digit", "numeric"}
	f.weekday = o.str("weekday", "", nsl...)
	f.era = o.str("era", "", nsl...)
	f.year = o.str("year", "", n2...)
	f.month = o.str("month", "", "2-digit", "numeric", "narrow", "short", "long")
	f.day = o.str("day", "", n2...)
	f.dayPeriod = o.str("dayPeriod", "", nsl...)
	f.hour = o.str("hour", "", n2...)
	f.minute = o.str("minute", "", n2...)
	f.second = o.str("second", "", n2...)
	f.frac = o.num("fractionalSecondDigits", 1, 3, 0)
	f.tzName = o.str("timeZoneName", "", "short", "long", "shortOffset", "longOffset", "shortGeneric", "longGeneric")
	o.str("formatMatcher", "", "basic", "best fit")
	styles := []string{"full", "long", "medium", "short"}
	f.dateStyle = o.str("dateStyle", "", styles...)
	f.timeStyle = o.str("timeStyle", "", styles...)
	if o.err != nil {
		return nil, o.err
	}
	date := f.weekday+f.year+f.month+f.day != ""
	clock := f.dayPeriod+f.hour+f.minute+f.second != "" || f.frac > 0
	if f.dateStyle+f.timeStyle != "" {
		if date || clock || f.era+f.tzName != "" {
			for _, k := range [][2]string{{"weekday", f.weekday}, {"era", f.era}, {"year", f.year}, {"month", f.month}, {"day", f.day}, {"dayPeriod", f.dayPeriod}, {"hour", f.hour}, {"minute", f.minute}, {"second", f.second}, {"fractionalSecondDigits", strconv.Itoa(f.frac)}, {"timeZoneName", f.tzName}} {
				if k[1] != "" && k[1] != "0" {
					st := "dateStyle"
					if f.dateStyle == "" {
						st = "timeStyle"
					}
					return nil, iso.typeError("Can't set option %s when %s is used", k[0], st)
				}
			}
		}
		if required == "date" && f.timeStyle != "" {
			return nil, iso.typeError("Invalid option : timeStyle")
		}
		if required == "time" && f.dateStyle != "" {
			return nil, iso.typeError("Invalid option : dateStyle")
		}
	} else {
		need := true
		if required != "time" && date {
			need = false
		}
		if required != "date" && clock {
			need = false
		}
		f.plain = need
		if need && defaults != "time" {
			f.year, f.month, f.day = "numeric", "numeric", "numeric"
		}
		if need && defaults != "date" {
			f.hour, f.minute, f.second = "numeric", "numeric", "numeric"
		}
	}
	f.h12 = true
	switch {
	case hasH12:
		f.h12 = h12
		f.hc = "h23"
		if h12 {
			f.hc = "h12"
		}
	case f.hc != "":
		f.h12 = f.hc == "h11" || f.hc == "h12"
	default:
		f.hc = "h12"
		if hc, ok := t.get("hc"); ok {
			f.hc = hc
			f.h12 = hc == "h11" || hc == "h12"
		} else if t.lang != "en" || t.region == "GB" {
			f.hc, f.h12 = "h23", false
		}
	}
	return f, nil
}

func two(n int) string { return fmt.Sprintf("%02d", n) }

func (f *dateFormat) parts(ms float64) []part {
	g := *f
	switch f.dateStyle {
	case "full":
		g.weekday, g.year, g.month, g.day = "long", "numeric", "long", "numeric"
	case "long":
		g.year, g.month, g.day = "numeric", "long", "numeric"
	case "medium":
		g.year, g.month, g.day = "numeric", "short", "numeric"
	case "short":
		g.year, g.month, g.day = "2-digit", "numeric", "numeric"
	}
	if f.timeStyle != "" {
		g.hour, g.minute = "numeric", "2-digit"
		if f.timeStyle != "short" {
			g.second = "2-digit"
		}
		if f.timeStyle == "full" {
			g.tzName = "long"
		}
		if f.timeStyle == "long" {
			g.tzName = "short"
		}
	}
	d := splitDate(ms + zoneAt(f.zone, ms))
	var l []part
	lit := func(s string) {
		if len(l) > 0 {
			l = append(l, part{"literal", s})
		}
	}
	name := func(s, w string) string {
		switch w {
		case "short":
			return s[:3]
		case "narrow":
			return s[:1]
		}
		return s
	}
	n := func(v int, w string) string {
		if w == "2-digit" {
			return two(v % 100)
		}
		return strconv.Itoa(v)
	}
	if g.weekday != "" {
		l = append(l, part{"weekday", name(dayNames[d.wd], g.weekday)})
	}
	year := d.y
	if g.era != "" && year <= 0 {
		year = 1 - year
	}
	textMonth := g.month != "" && g.month != "numeric" && g.month != "2-digit"
	switch {
	case textMonth:
		lit(", ")
		l = append(l, part{"month", name(monthNames[d.mon], g.month)})
		if g.day != "" {
			lit(" ")
			l = append(l, part{"day", n(d.d, g.day)})
		}
		if g.year != "" {
			if g.day != "" {
				lit(", ")
			} else {
				lit(" ")
			}
			l = append(l, part{"year", n(year, g.year)})
		}
	default:
		sep := ", "
		for _, x := range []part{{"month", ""}, {"day", ""}, {"year", ""}} {
			v := ""
			switch {
			case x.typ == "month" && g.month != "":
				v = n(d.mon+1, g.month)
			case x.typ == "day" && g.day != "":
				v = n(d.d, g.day)
			case x.typ == "year" && g.year != "":
				v = n(year, g.year)
			}
			if v == "" {
				continue
			}
			lit(sep)
			sep = "/"
			l = append(l, part{x.typ, v})
		}
	}
	if g.era != "" {
		lit(" ")
		e := map[string][2]string{"long": {"Before Christ", "Anno Domini"}, "short": {"BC", "AD"}, "narrow": {"B", "A"}}[g.era]
		l = append(l, part{"era", e[b2i(d.y > 0)]})
	}
	if g.hour+g.minute+g.second+g.dayPeriod != "" || g.frac > 0 {
		if f.dateStyle == "full" || f.dateStyle == "long" {
			lit(" at ")
		} else {
			lit(", ")
		}
		start := len(l)
		colon := func() {
			if len(l) > start {
				l = append(l, part{"literal", ":"})
			}
		}
		if g.hour != "" {
			h := d.h
			switch g.hc {
			case "h11":
				h %= 12
			case "h12":
				if h %= 12; h == 0 {
					h = 12
				}
			case "h24":
				if h == 0 {
					h = 24
				}
			}
			if g.hour == "2-digit" || !g.h12 {
				l = append(l, part{"hour", two(h)})
			} else {
				l = append(l, part{"hour", strconv.Itoa(h)})
			}
		}
		if g.minute != "" {
			colon()
			if len(l) > start || g.second != "" {
				l = append(l, part{"minute", two(d.min)})
			} else {
				l = append(l, part{"minute", strconv.Itoa(d.min)})
			}
		}
		if g.second != "" {
			colon()
			if len(l) > start {
				l = append(l, part{"second", two(d.s)})
			} else {
				l = append(l, part{"second", strconv.Itoa(d.s)})
			}
		}
		if g.frac > 0 {
			if len(l) > start {
				l = append(l, part{"literal", "."})
			}
			l = append(l, part{"fractionalSecond", fmt.Sprintf("%03d", d.ms)[:g.frac]})
		}
		if g.dayPeriod != "" {
			if len(l) > start {
				l = append(l, part{"literal", " "})
			}
			p := "at night"
			switch {
			case d.h == 12:
				p = "noon"
			case d.h >= 6 && d.h < 12:
				p = "in the morning"
			case d.h > 12 && d.h < 18:
				p = "in the afternoon"
			case d.h >= 18 && d.h < 21:
				p = "in the evening"
			}
			l = append(l, part{"dayPeriod", p})
		} else if g.hour != "" && g.h12 {
			ap := "AM"
			if d.h >= 12 {
				ap = "PM"
			}
			l = append(l, part{"literal", " "}, part{"dayPeriod", ap})
		}
	}
	if g.tzName != "" {
		if g.hour+g.minute+g.second == "" {
			lit(", ")
		} else {
			lit(" ")
		}
		l = append(l, part{"timeZoneName", f.zoneText(ms, g.tzName)})
	}
	return l
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (f *dateFormat) zoneText(ms float64, style string) string {
	ab, off := time.UnixMilli(int64(ms)).In(f.zone).Zone()
	off /= 60
	gmt := func(long bool) string {
		if off == 0 {
			return "GMT"
		}
		if long {
			return "GMT" + offsetString(off, ":")
		}
		s := offsetString(off, ":")
		s = strings.TrimSuffix(s, ":00")
		if s[1] == '0' {
			s = s[:1] + s[2:]
		}
		return "GMT" + s
	}
	us := strings.Contains(" EST EDT CST CDT MST MDT PST PDT HST AKST AKDT UTC ", " "+ab+" ") && off <= 0
	switch style {
	case "shortOffset":
		return gmt(false)
	case "longOffset":
		return gmt(true)
	case "long":
		if n := zoneLongName(f.zone, ms); !strings.HasPrefix(n, "GMT") {
			return n
		}
		return gmt(true)
	case "shortGeneric":
		if us && len(ab) == 3 && ab != "UTC" {
			return ab[:1] + "T"
		}
	case "longGeneric":
		return strings.NewReplacer(" Standard", "", " Daylight", "").Replace(zoneLongName(f.zone, ms))
	}
	if us {
		return ab
	}
	return gmt(false)
}

func (iso *Isolate) formatDate(ctx Ctx, ms float64, locales, opts V, required string) (V, error) {
	def := required
	if required == "any" {
		def = "all"
	}
	f, err := iso.newDateFormat(ctx, locales, opts, required, def)
	if err != nil {
		return V{}, err
	}
	if math.IsNaN(ms) {
		return str("Invalid Date"), nil
	}
	return str(joinPartList(f.parts(ms))), nil
}

// --- Collation ---

type collator struct {
	loc                               localeTag
	usage, sensitivity, caseFirst, co string
	numeric, punct                    bool
	bound                             V
}

// collKey maps a character to its place in the root collation: white space,
// punctuation, symbols, digits, letters.
func collKey(r rune) int {
	switch {
	case value.IsSpace(r):
		return int(r)
	case r < 128 && !unicode.IsLetter(r) && !unicode.IsDigit(r):
		if i := strings.IndexRune("_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$", r); i >= 0 {
			return 0x100 + i
		}
		return 0x90
	case unicode.IsDigit(r):
		return 0x100000 + int(r)
	case unicode.IsLetter(r):
		return 0x200000 + int(unicode.ToLower(r))
	}
	return 0x1000 + int(r)
}

func (c *collator) compare(a, b string) int {
	if a == b {
		return 0
	}
	x, y := []rune(norm.NFD.String(a)), []rune(norm.NFD.String(b))
	accent, cas := 0, 0
	i, j := 0, 0
	skip := func(l []rune, i int) int {
		for i < len(l) && c.punct && (unicode.IsPunct(l[i]) || unicode.IsSpace(l[i])) {
			i++
		}
		return i
	}
	marks := func(l []rune, i int) (string, int) {
		k := i
		for k < len(l) && unicode.Is(unicode.Mn, l[k]) {
			k++
		}
		return string(l[i:k]), k
	}
	for {
		i, j = skip(x, i), skip(y, j)
		if i >= len(x) || j >= len(y) {
			if i < len(x) {
				return 1
			}
			if j < len(y) {
				return -1
			}
			break
		}
		if c.numeric && unicode.IsDigit(x[i]) && unicode.IsDigit(y[j]) {
			num := func(l []rune, i int) (string, int) {
				k := i
				for k < len(l) && unicode.IsDigit(l[k]) {
					k++
				}
				return strings.TrimLeft(string(l[i:k]), "0"), k
			}
			var p, q string
			p, i = num(x, i)
			q, j = num(y, j)
			if len(p) != len(q) {
				return 2*b2i(len(p) > len(q)) - 1
			}
			if p != q {
				return strings.Compare(p, q)
			}
			continue
		}
		p, q := collKey(x[i]), collKey(y[j])
		if p != q {
			return 2*b2i(p > q) - 1
		}
		if cas == 0 && x[i] != y[j] {
			cas = 1
			if unicode.IsLower(x[i]) != (c.caseFirst == "upper") {
				cas = -1
			}
		}
		var m, n string
		m, i = marks(x, i+1)
		n, j = marks(y, j+1)
		if accent == 0 {
			accent = strings.Compare(m, n)
		}
	}
	if accent != 0 && (c.sensitivity == "accent" || c.sensitivity == "variant") {
		return accent
	}
	if cas != 0 && (c.sensitivity == "case" || c.sensitivity == "variant") {
		return cas
	}
	return 0
}

func (iso *Isolate) newCollator(ctx Ctx, locales, opts V) (*collator, error) {
	t, err := iso.resolveLocale(ctx, locales)
	if err != nil {
		return nil, err
	}
	o, err := iso.getOptions(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	c := &collator{loc: t, co: "default"}
	c.usage = o.str("usage", "sort", "sort", "search")
	o.str("localeMatcher", "", "lookup", "best fit")
	if co := o.str("collation", ""); co != "" && o.err == nil && !validType(co) {
		return nil, iso.throw("RangeError", "Invalid collation : %s", co)
	}
	n, has := o.boolean("numeric")
	if !has {
		v, ok := t.get("kn")
		n = ok && v != "false"
	}
	c.numeric = n
	c.caseFirst = o.str("caseFirst", "", "upper", "lower", "false")
	if c.caseFirst == "" {
		c.caseFirst = "false"
		if v, ok := t.get("kf"); ok {
			c.caseFirst = v
		}
	}
	c.sensitivity = o.str("sensitivity", "variant", "base", "accent", "case", "variant")
	c.punct, _ = o.boolean("ignorePunctuation")
	return c, o.err
}

func (iso *Isolate) localeCompare(ctx Ctx, a, b string, locales, opts V) (V, error) {
	c := &collator{sensitivity: "variant"}
	if locales.Kind != kindUndef || opts.Kind != kindUndef {
		var err error
		if c, err = iso.newCollator(ctx, locales, opts); err != nil {
			return V{}, err
		}
	}
	return intv(c.compare(a, b)), nil
}

// --- The namespace ---

func (iso *Isolate) installIntl() {
	in := iso.newObj(iso.objProto)
	iso.global.Define("Intl", value.FromObject(in), value.HiddenFlags)
	iso.tag(in, "Intl")
	strs := func(l []string) V {
		out := make([]V, len(l))
		for i, s := range l {
			out[i] = str(s)
		}
		return iso.array(out)
	}
	iso.method(in, "getCanonicalLocales", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		l, err := iso.localeList(ctx, arg(a, 0))
		return strs(l), err
	})
	iso.method(in, "supportedValuesOf", 1, func(ctx Ctx, _ V, a []V) (V, error) {
		k, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		var l []string
		switch k {
		case "calendar":
			l = strings.Fields("gregory iso8601")
		case "collation":
			l = strings.Fields("emoji eor")
		case "currency":
			for c := range currencySymbols {
				l = append(l, c)
			}
			for c := range currencyDigits {
				if !slices.Contains(l, c) {
					l = append(l, c)
				}
			}
		case "numberingSystem":
			l = []string{"latn"}
		case "timeZone":
			for _, z := range zoneByOffsets {
				l = append(l, z)
			}
		case "unit":
			for u := range units {
				l = append(l, u)
			}
		default:
			return V{}, iso.throw("RangeError", "Invalid key : %s", k)
		}
		slices.Sort(l)
		return strs(l), nil
	})
	// class defines a constructor of Intl. If call is set it can be called
	// without new.
	class := func(name string, n int, call bool, mk func(ctx Ctx, a []V) (any, error)) (*value.Object, func(m string, this V) (any, error)) {
		p := iso.newObj(iso.objProto)
		full := "Intl." + name
		var f *value.Function
		build := func(ctx Ctx, nt V, a []V) (V, error) {
			if nt.Kind == kindUndef {
				nt = value.FromFunc(f)
			}
			o, err := iso.newFrom(ctx, nt, p)
			if err != nil {
				return V{}, err
			}
			o.Data, err = mk(ctx, a)
			return value.FromObject(o), err
		}
		f = &value.Function{Name: name, NParams: n, New: build, Strict: true}
		f.Native = func(ctx Ctx, _ V, a []V) (V, error) {
			if !call {
				return V{}, iso.typeError("Constructor %s requires 'new'", full)
			}
			return build(ctx, V{}, a)
		}
		c := f.Own(iso.shapes)
		c.Define("prototype", value.FromObject(p), 0)
		p.Define("constructor", value.FromFunc(f), value.HiddenFlags)
		in.Define(name, value.FromFunc(f), value.HiddenFlags)
		iso.tag(p, full)
		if name != "Locale" {
			iso.method(c, "supportedLocalesOf", 1, func(ctx Ctx, _ V, a []V) (V, error) {
				l, err := iso.localeList(ctx, arg(a, 0))
				if err != nil {
					return V{}, err
				}
				o, err := iso.getOptions(ctx, arg(a, 1), true)
				if err != nil {
					return V{}, err
				}
				if o.str("localeMatcher", "", "lookup", "best fit"); o.err != nil {
					return V{}, o.err
				}
				var out []string
				for _, s := range l {
					if t, _ := parseLocale(s); slices.Contains(availableLangs, t.lang) {
						out = append(out, s)
					}
				}
				return strs(out), nil
			})
		}
		zero, _ := mk(iso.curCtx(), nil)
		same := func(a, b any) bool { return fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b) }
		if zero == nil {
			same = func(a, _ any) bool { return a != nil }
		}
		return p, func(m string, this V) (any, error) {
			if this.Kind == value.KindObject && this.Obj().Data != nil && same(this.Obj().Data, zero) {
				return this.Obj().Data, nil
			}
			return nil, iso.incompatible(full+".prototype."+m, this)
		}
	}
	rec := func(kv ...any) V {
		o := iso.newObj(iso.objProto)
		for i := 0; i < len(kv); i += 2 {
			switch v := kv[i+1].(type) {
			case string:
				if v != "" {
					o.Set(kv[i].(string), str(v))
				}
			case int:
				o.Set(kv[i].(string), intv(v))
			case bool:
				o.Set(kv[i].(string), boolv(v))
			case V:
				o.Set(kv[i].(string), v)
			}
		}
		return value.FromObject(o)
	}

	// NumberFormat
	np, nThis := class("NumberFormat", 0, true, func(ctx Ctx, a []V) (any, error) { return iso.newNumFormat(ctx, arg(a, 0), arg(a, 1)) })
	iso.getter(np, "format", "format", func(_ Ctx, this V, _ []V) (V, error) {
		x, err := nThis("format", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*numFormat)
		if f.bound.Kind == kindUndef {
			f.bound = iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) {
				v, err := iso.intlNumber(ctx, arg(a, 0))
				if err != nil {
					return V{}, err
				}
				return str(joinPartList(f.parts(v))), nil
			})
		}
		return f.bound, nil
	})
	iso.method(np, "formatToParts", 1, func(ctx Ctx, this V, a []V) (V, error) {
		x, err := nThis("formatToParts", this)
		if err != nil {
			return V{}, err
		}
		v, err := iso.intlNumber(ctx, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return iso.partsArray(x.(*numFormat).parts(v), nil), nil
	})
	nRange := func(ctx Ctx, name string, this V, a []V) (*numFormat, V, V, error) {
		x, err := nThis(name, this)
		if err != nil {
			return nil, V{}, V{}, err
		}
		for i, k := range []string{"start", "end"} {
			if arg(a, i).Kind == kindUndef {
				return nil, V{}, V{}, iso.typeError("Invalid argument %s", k)
			}
		}
		s, err := iso.intlNumber(ctx, a[0])
		if err != nil {
			return nil, V{}, V{}, err
		}
		e, err := iso.intlNumber(ctx, a[1])
		if err == nil && (s.IsNumeric() && math.IsNaN(s.ToNumber()) || e.IsNumeric() && math.IsNaN(e.ToNumber())) {
			err = iso.throw("RangeError", "Invalid argument")
		}
		return x.(*numFormat), s, e, err
	}
	iso.method(np, "formatRange", 2, func(ctx Ctx, this V, a []V) (V, error) {
		f, s, e, err := nRange(ctx, "formatRange", this, a)
		if err != nil {
			return V{}, err
		}
		x, y := joinPartList(f.parts(s)), joinPartList(f.parts(e))
		if x == y {
			return str("~" + x), nil
		}
		sep := "–"
		if f.style == "currency" {
			sep = " – "
		}
		return str(x + sep + y), nil
	})
	digits := func(f *numFormat, kv []any) []any {
		kv = append(kv, "minimumIntegerDigits", f.minInt)
		if f.maxSig == 0 || f.priority != "auto" {
			kv = append(kv, "minimumFractionDigits", f.minFrac, "maximumFractionDigits", f.maxFrac)
		}
		if f.maxSig > 0 {
			kv = append(kv, "minimumSignificantDigits", f.minSig, "maximumSignificantDigits", f.maxSig)
		}
		return kv
	}
	iso.method(np, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := nThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*numFormat)
		kv := []any{"locale", f.loc.base(), "numberingSystem", f.nu, "style", f.style}
		sign, acc := strings.CutSuffix(f.sign, " accounting")
		if f.style == "currency" {
			cs := "standard"
			if acc {
				cs = "accounting"
			}
			kv = append(kv, "currency", f.currency, "currencyDisplay", f.display, "currencySign", cs)
		}
		if f.style == "unit" {
			kv = append(kv, "unit", f.unit, "unitDisplay", f.unitDisp)
		}
		kv = digits(f, kv)
		var g any = f.grouping
		if f.grouping == "false" {
			g = false
		}
		kv = append(kv, "useGrouping", g, "notation", f.notation)
		if f.notation == "compact" {
			kv = append(kv, "compactDisplay", f.compact)
		}
		return rec(append(kv, "signDisplay", sign, "roundingIncrement", f.increment, "roundingMode", f.rounding, "roundingPriority", f.priority, "trailingZeroDisplay", f.zeros)...), nil
	})

	// DateTimeFormat
	dp, dThis := class("DateTimeFormat", 0, true, func(ctx Ctx, a []V) (any, error) {
		return iso.newDateFormat(ctx, arg(a, 0), arg(a, 1), "any", "date")
	})
	when := func(ctx Ctx, v V) (float64, error) {
		t := float64(time.Now().UnixMilli())
		if v.Kind != kindUndef {
			var err error
			if t, err = ignition.ToNumber(ctx, iso, v); err != nil {
				return 0, err
			}
		}
		if t = timeClip(t); t != t {
			return 0, iso.throw("RangeError", "Invalid time value")
		}
		return t, nil
	}
	// show formats a time in milliseconds or a Temporal object.
	show := func(ctx Ctx, f *dateFormat, v V) ([]part, error) {
		if x := slot(v); x != nil && !isDuration(v) {
			g, t, err := iso.temporalFormat(f, x)
			if err != nil {
				return nil, err
			}
			return g.parts(t), nil
		}
		t, err := when(ctx, v)
		if err != nil {
			return nil, err
		}
		return f.parts(t), nil
	}
	iso.getter(dp, "format", "format", func(_ Ctx, this V, _ []V) (V, error) {
		x, err := dThis("format", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*dateFormat)
		if f.bound.Kind == kindUndef {
			f.bound = iso.fn("", 1, func(ctx Ctx, _ V, a []V) (V, error) {
				l, err := show(ctx, f, arg(a, 0))
				return str(joinPartList(l)), err
			})
		}
		return f.bound, nil
	})
	iso.method(dp, "formatToParts", 1, func(ctx Ctx, this V, a []V) (V, error) {
		x, err := dThis("formatToParts", this)
		if err != nil {
			return V{}, err
		}
		l, err := show(ctx, x.(*dateFormat), arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return iso.partsArray(l, nil), nil
	})
	dRange := func(ctx Ctx, name string, this V, a []V) ([]part, []part, error) {
		x, err := dThis(name, this)
		if err != nil {
			return nil, nil, err
		}
		if arg(a, 0).Kind == kindUndef || arg(a, 1).Kind == kindUndef {
			return nil, nil, iso.typeError("startDate or endDate cannot be undefined")
		}
		f := x.(*dateFormat)
		if p, q := slot(a[0]), slot(a[1]); (p != nil || q != nil) && reflect.TypeOf(p) != reflect.TypeOf(q) {
			return nil, nil, iso.typeError("startDate and endDate must be of the same type")
		}
		s, err := show(ctx, f, a[0])
		if err != nil {
			return nil, nil, err
		}
		e, err := show(ctx, f, a[1])
		return s, e, err
	}
	iso.method(dp, "formatRange", 2, func(ctx Ctx, this V, a []V) (V, error) {
		s, e, err := dRange(ctx, "formatRange", this, a)
		if err != nil {
			return V{}, err
		}
		x, y := joinPartList(s), joinPartList(e)
		if x == y {
			return str(x), nil
		}
		return str(x + " – " + y), nil
	})
	iso.method(dp, "formatRangeToParts", 2, func(ctx Ctx, this V, a []V) (V, error) {
		s, e, err := dRange(ctx, "formatRangeToParts", this, a)
		if err != nil {
			return V{}, err
		}
		l := s
		src := func(i int) string { return "shared" }
		if joinPartList(s) != joinPartList(e) {
			l = append(append(append([]part{}, s...), part{"literal", " – "}), e...)
			src = func(i int) string {
				if i < len(s) {
					return "startRange"
				} else if i == len(s) {
					return "shared"
				}
				return "endRange"
			}
		}
		return iso.partsArray(l, func(o *value.Object, i int) { o.Set("source", str(src(i))) }), nil
	})
	iso.method(dp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := dThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*dateFormat)
		kv := []any{"locale", f.loc.base(), "calendar", f.ca, "numberingSystem", f.nu, "timeZone", f.tz}
		if f.hour != "" || f.timeStyle != "" {
			kv = append(kv, "hourCycle", f.hc, "hour12", f.h12)
		}
		minute, second := f.minute, f.second
		if f.hour != "" && minute != "" {
			minute = "2-digit"
		}
		if minute != "" && second != "" {
			minute, second = "2-digit", "2-digit"
		}
		kv = append(kv, "weekday", f.weekday, "era", f.era, "year", f.year, "month", f.month, "day", f.day, "dayPeriod", f.dayPeriod, "hour", f.hour, "minute", minute, "second", second)
		if f.frac > 0 {
			kv = append(kv, "fractionalSecondDigits", f.frac)
		}
		return rec(append(kv, "timeZoneName", f.tzName, "dateStyle", f.dateStyle, "timeStyle", f.timeStyle)...), nil
	})

	// Collator
	cp, cThis := class("Collator", 0, true, func(ctx Ctx, a []V) (any, error) { return iso.newCollator(ctx, arg(a, 0), arg(a, 1)) })
	iso.getter(cp, "compare", "compare", func(_ Ctx, this V, _ []V) (V, error) {
		x, err := cThis("compare", this)
		if err != nil {
			return V{}, err
		}
		c := x.(*collator)
		if c.bound.Kind == kindUndef {
			c.bound = iso.fn("", 2, func(ctx Ctx, _ V, a []V) (V, error) {
				s, err := ignition.ToStr(ctx, iso, arg(a, 0))
				if err != nil {
					return V{}, err
				}
				t, err := ignition.ToStr(ctx, iso, arg(a, 1))
				return intv(c.compare(s, t)), err
			})
		}
		return c.bound, nil
	})
	iso.method(cp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := cThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		c := x.(*collator)
		return rec("locale", c.loc.base(), "usage", c.usage, "sensitivity", c.sensitivity, "ignorePunctuation", c.punct, "collation", c.co, "numeric", c.numeric, "caseFirst", c.caseFirst), nil
	})

	// PluralRules
	type plural struct {
		loc localeTag
		typ string
		nf  *numFormat
	}
	pp, pThis := class("PluralRules", 0, false, func(ctx Ctx, a []V) (any, error) {
		t, err := iso.resolveLocale(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		o, err := iso.getOptions(ctx, arg(a, 1), true)
		if err != nil {
			return nil, err
		}
		r := &plural{loc: t, nf: &numFormat{notation: "standard", grouping: "false", sign: "never", style: "decimal"}}
		o.str("localeMatcher", "", "lookup", "best fit")
		r.typ = o.str("type", "cardinal", "cardinal", "ordinal")
		r.nf.readDigits(o, 0, 3)
		return r, o.err
	})
	sel := func(r *plural, v float64) string {
		s := joinPartList(r.nf.parts(num(math.Abs(v))))
		if r.typ == "cardinal" {
			if s == "1" {
				return "one"
			}
			return "other"
		}
		if !isDigits(s) {
			return "other"
		}
		t := s[max(len(s)-2, 0):]
		if len(t) == 2 && t[0] == '1' {
			return "other"
		}
		switch t[len(t)-1] {
		case '1':
			return "one"
		case '2':
			return "two"
		case '3':
			return "few"
		}
		return "other"
	}
	iso.method(pp, "select", 1, func(ctx Ctx, this V, a []V) (V, error) {
		x, err := pThis("select", this)
		if err != nil {
			return V{}, err
		}
		f, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		return str(sel(x.(*plural), f)), nil
	})
	iso.method(pp, "selectRange", 2, func(ctx Ctx, this V, a []V) (V, error) {
		x, err := pThis("selectRange", this)
		if err != nil {
			return V{}, err
		}
		if arg(a, 0).Kind == kindUndef || arg(a, 1).Kind == kindUndef {
			return V{}, iso.typeError("Invalid argument")
		}
		if _, err := ignition.ToNumber(ctx, iso, a[0]); err != nil {
			return V{}, err
		}
		f, err := ignition.ToNumber(ctx, iso, a[1])
		if err != nil {
			return V{}, err
		}
		if x.(*plural).typ == "cardinal" {
			return str("other"), nil
		}
		return str(sel(x.(*plural), f)), nil
	})
	iso.method(pp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := pThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		r := x.(*plural)
		cats := []string{"one", "other"}
		if r.typ == "ordinal" {
			cats = []string{"few", "one", "two", "other"}
		}
		kv := digits(r.nf, []any{"locale", r.loc.base(), "type", r.typ})
		return rec(append(kv, "pluralCategories", strs(cats), "roundingIncrement", r.nf.increment, "roundingMode", r.nf.rounding, "roundingPriority", r.nf.priority, "trailingZeroDisplay", r.nf.zeros)...), nil
	})

	// ListFormat
	type listFormat struct {
		loc        localeTag
		typ, style string
	}
	lp, lThis := class("ListFormat", 0, false, func(ctx Ctx, a []V) (any, error) {
		t, err := iso.resolveLocale(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		o, err := iso.getOptions(ctx, arg(a, 1), false)
		if err != nil {
			return nil, err
		}
		o.str("localeMatcher", "", "lookup", "best fit")
		f := &listFormat{loc: t}
		f.typ = o.str("type", "conjunction", "conjunction", "disjunction", "unit")
		f.style = o.str("style", "long", "long", "short", "narrow")
		return f, o.err
	})
	listParts := func(ctx Ctx, name string, this, v V) ([]part, error) {
		x, err := lThis(name, this)
		if err != nil {
			return nil, err
		}
		f := x.(*listFormat)
		var l []string
		if v.Kind != kindUndef {
			if err := ignition.Iterate(ctx, iso, v, func(e V) error {
				if e.Kind != value.KindString {
					return iso.typeError("Iterable yielded %s which is not a string", ignition.Describe2(e))
				}
				l = append(l, e.Str)
				return nil
			}); err != nil {
				return nil, err
			}
		}
		word := map[string]string{"conjunction": "and", "disjunction": "or", "unit": ""}[f.typ]
		if f.typ == "conjunction" && f.style == "short" {
			word = "&"
		}
		sep, end, pair := ", ", ", "+word+" ", " "+word+" "
		if f.typ == "conjunction" && f.style == "narrow" {
			end, pair = ", ", ", "
		}
		if f.typ == "unit" {
			end, pair = ", ", ", "
			if f.style == "narrow" {
				sep, end, pair = " ", " ", " "
			}
		}
		var out []part
		for i, s := range l {
			if i > 0 {
				switch {
				case len(l) == 2:
					out = append(out, part{"literal", pair})
				case i == len(l)-1:
					out = append(out, part{"literal", end})
				default:
					out = append(out, part{"literal", sep})
				}
			}
			out = append(out, part{"element", s})
		}
		return out, nil
	}
	iso.method(lp, "format", 1, func(ctx Ctx, this V, a []V) (V, error) {
		l, err := listParts(ctx, "format", this, arg(a, 0))
		return str(joinPartList(l)), err
	})
	iso.method(lp, "formatToParts", 1, func(ctx Ctx, this V, a []V) (V, error) {
		l, err := listParts(ctx, "formatToParts", this, arg(a, 0))
		return iso.partsArray(l, nil), err
	})
	iso.method(lp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := lThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*listFormat)
		return rec("locale", f.loc.base(), "type", f.typ, "style", f.style), nil
	})

	// RelativeTimeFormat
	type relFormat struct {
		loc            localeTag
		style, numeric string
		nf             *numFormat
	}
	rp, rThis := class("RelativeTimeFormat", 0, false, func(ctx Ctx, a []V) (any, error) {
		t, err := iso.resolveLocale(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		o, err := iso.getOptions(ctx, arg(a, 1), true)
		if err != nil {
			return nil, err
		}
		o.str("localeMatcher", "", "lookup", "best fit")
		if nu := o.str("numberingSystem", ""); nu != "" && o.err == nil && !validType(nu) {
			return nil, iso.throw("RangeError", "Invalid numberingSystem : %s", nu)
		}
		f := &relFormat{loc: t}
		f.style = o.str("style", "long", "long", "short", "narrow")
		f.numeric = o.str("numeric", "always", "always", "auto")
		if o.err != nil {
			return nil, o.err
		}
		f.nf, err = iso.newNumFormat(ctx, V{}, V{})
		return f, err
	})
	relParts := func(ctx Ctx, name string, this V, a []V) ([]part, string, error) {
		x, err := rThis(name, this)
		if err != nil {
			return nil, "", err
		}
		f := x.(*relFormat)
		v, err := ignition.ToNumber(ctx, iso, arg(a, 0))
		if err != nil {
			return nil, "", err
		}
		u, err := ignition.ToStr(ctx, iso, arg(a, 1))
		if err != nil {
			return nil, "", err
		}
		unit := strings.TrimSuffix(u, "s")
		if !slices.Contains([]string{"second", "minute", "hour", "day", "week", "month", "quarter", "year"}, unit) {
			return nil, "", iso.throw("RangeError", "Invalid unit argument for %s() '%s'", name, u)
		}
		if !finiteAll(v) {
			return nil, "", iso.throw("RangeError", "Invalid time value")
		}
		if f.numeric == "auto" {
			key := unit + strconv.FormatFloat(v+0, 'g', -1, 64)
			s := map[string]string{"day0": "today", "day1": "tomorrow", "day-1": "yesterday", "second0": "now"}[key]
			if s == "" && unit != "day" && (v == 0 || v == 1 || v == -1) && !(v != 0 && (unit == "hour" || unit == "minute" || unit == "second")) {
				s = map[float64]string{0: "this ", 1: "next ", -1: "last "}[v] + unit
			}
			if s != "" {
				return []part{{"literal", s}}, "", nil
			}
		}
		l := f.nf.parts(num(math.Abs(v)))
		one := joinPartList(l) == "1"
		text := unit
		if f.style != "long" {
			text = map[string]string{"second": "sec.", "minute": "min.", "hour": "hr.", "week": "wk.", "month": "mo.", "quarter": "qtr.", "year": "yr."}[unit]
			if f.style == "narrow" {
				text = map[string]string{"second": "s", "minute": "min", "hour": "h", "week": "w", "month": "mo", "quarter": "q", "year": "y", "day": "d"}[unit]
			}
			if text == "" {
				text = unit
			}
		}
		if !one && f.style != "narrow" {
			if unit == "quarter" && f.style == "short" {
				text = "qtrs."
			} else if !strings.HasSuffix(text, ".") {
				text += "s"
			}
		}
		if f.style != "narrow" {
			text = " " + text
		}
		if math.Signbit(v) {
			return append(l, part{"literal", text + " ago"}), unit, nil
		}
		return append(append([]part{{"literal", "in "}}, l...), part{"literal", text}), unit, nil
	}
	iso.method(rp, "format", 2, func(ctx Ctx, this V, a []V) (V, error) {
		l, _, err := relParts(ctx, "Intl.RelativeTimeFormat.prototype.format", this, a)
		return str(joinPartList(l)), err
	})
	iso.method(rp, "formatToParts", 2, func(ctx Ctx, this V, a []V) (V, error) {
		l, unit, err := relParts(ctx, "Intl.RelativeTimeFormat.prototype.formatToParts", this, a)
		return iso.partsArray(l, func(o *value.Object, i int) {
			if l[i].typ != "literal" {
				o.Set("unit", str(unit))
			}
		}), err
	})
	iso.method(rp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := rThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*relFormat)
		return rec("locale", f.loc.base(), "style", f.style, "numeric", f.numeric, "numberingSystem", "latn"), nil
	})

	// DisplayNames
	type displayNames struct {
		loc                               localeTag
		style, typ, fallback, langDisplay string
	}
	xp, xThis := class("DisplayNames", 2, false, func(ctx Ctx, a []V) (any, error) {
		t, err := iso.resolveLocale(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		if !arg(a, 1).IsObject() {
			return nil, iso.typeError("Incorrect options information provided")
		}
		o, _ := iso.getOptions(ctx, a[1], false)
		f := &displayNames{loc: t}
		o.str("localeMatcher", "", "lookup", "best fit")
		f.style = o.str("style", "long", "narrow", "short", "long")
		f.typ = o.str("type", "", "language", "region", "script", "currency", "calendar", "dateTimeField")
		if f.typ == "" && o.err == nil {
			return nil, iso.typeError("Required option \"type\" must not be undefined")
		}
		f.fallback = o.str("fallback", "code", "code", "none")
		f.langDisplay = o.str("languageDisplay", "dialect", "dialect", "standard")
		return f, o.err
	})
	iso.method(xp, "of", 1, func(ctx Ctx, this V, a []V) (V, error) {
		x, err := xThis("of", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*displayNames)
		code, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		bad := func() (V, error) {
			return V{}, iso.throw("RangeError", "Invalid argument to Intl.DisplayNames.prototype.of")
		}
		name := ""
		switch f.typ {
		case "language":
			t, ok := parseLocale(code)
			if !ok {
				return bad()
			}
			code = t.String()
			if name = langNames[t.lang]; name != "" && t.region != "" {
				if d := map[string]string{"en-US": "American English", "en-GB": "British English", "en-AU": "Australian English", "en-CA": "Canadian English", "fr-CA": "Canadian French", "fr-CH": "Swiss French", "es-MX": "Mexican Spanish", "es-ES": "European Spanish", "pt-BR": "Brazilian Portuguese", "pt-PT": "European Portuguese"}[t.lang+"-"+t.region]; d != "" && f.langDisplay == "dialect" {
					name = d
				} else {
					r := regionNames[t.region]
					if r == "" {
						r = t.region
					}
					name += " (" + r + ")"
				}
			}
		case "region":
			if !(len(code) == 2 && isAlpha(code) || len(code) == 3 && isDigits(code)) {
				return bad()
			}
			code = strings.ToUpper(code)
			name = regionNames[code]
		case "script":
			if len(code) != 4 || !isAlpha(code) {
				return bad()
			}
			code = strings.ToUpper(code[:1]) + strings.ToLower(code[1:])
			name = map[string]string{"Latn": "Latin", "Cyrl": "Cyrillic", "Arab": "Arabic", "Hans": "Simplified Han", "Hant": "Traditional Han", "Grek": "Greek", "Hebr": "Hebrew", "Jpan": "Japanese", "Kore": "Korean", "Deva": "Devanagari", "Thai": "Thai"}[code]
		case "currency":
			if len(code) != 3 || !isAlpha(code) {
				return bad()
			}
			code = strings.ToUpper(code)
			if name = currencyNames[code]; name != "" {
				w := strings.Fields(strings.TrimSuffix(name, "s"))
				for i := range w {
					w[i] = strings.ToUpper(w[i][:1]) + w[i][1:]
				}
				name = strings.Join(w, " ")
			}
			if f.style != "long" && currencySymbols[code] != "" {
				name = currencySymbols[code]
			}
		case "calendar":
			if !validType(code) {
				return bad()
			}
			name = map[string]string{"gregory": "Gregorian Calendar", "iso8601": "Gregorian Calendar (Year First)", "buddhist": "Buddhist Calendar", "japanese": "Japanese Calendar"}[code]
		case "dateTimeField":
			name = map[string]string{"era": "era", "year": "year", "quarter": "quarter", "month": "month", "weekOfYear": "week", "weekday": "day of the week", "day": "day", "dayPeriod": "AM/PM", "hour": "hour", "minute": "minute", "second": "second", "timeZoneName": "time zone"}[code]
			if name == "" {
				return bad()
			}
		}
		if name == "" {
			if f.fallback == "none" {
				return V{}, nil
			}
			name = code
		}
		return str(name), nil
	})
	iso.method(xp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := xThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*displayNames)
		kv := []any{"locale", f.loc.base(), "style", f.style, "type", f.typ, "fallback", f.fallback}
		if f.typ == "language" {
			kv = append(kv, "languageDisplay", f.langDisplay)
		}
		return rec(kv...), nil
	})

	iso.installSegmenter(class, rec)
	iso.installLocale(class, strs, rec)
}

var langNames = map[string]string{"en": "English", "es": "Spanish", "fr": "French", "de": "German", "ja": "Japanese", "zh": "Chinese", "ko": "Korean", "it": "Italian", "pt": "Portuguese", "ru": "Russian", "ar": "Arabic", "hi": "Hindi", "nl": "Dutch", "sv": "Swedish", "pl": "Polish", "tr": "Turkish", "he": "Hebrew", "da": "Danish", "fi": "Finnish", "no": "Norwegian", "nb": "Norwegian Bokmål", "cs": "Czech", "el": "Greek", "hu": "Hungarian", "th": "Thai", "vi": "Vietnamese", "uk": "Ukrainian", "id": "Indonesian", "ro": "Romanian", "bg": "Bulgarian", "hr": "Croatian", "sk": "Slovak", "fa": "Persian", "bn": "Bangla", "ta": "Tamil", "te": "Telugu", "ur": "Urdu", "ms": "Malay", "fil": "Filipino", "ca": "Catalan", "sr": "Serbian"}

var regionNames = map[string]string{"US": "United States", "GB": "United Kingdom", "CA": "Canada", "DE": "Germany", "FR": "France", "JP": "Japan", "CN": "China", "IN": "India", "BR": "Brazil", "MX": "Mexico", "ES": "Spain", "IT": "Italy", "AU": "Australia", "KR": "South Korea", "RU": "Russia", "NL": "Netherlands", "SE": "Sweden", "CH": "Switzerland", "AT": "Austria", "BE": "Belgium", "PL": "Poland", "PT": "Portugal", "TR": "Türkiye", "UA": "Ukraine", "IE": "Ireland", "NZ": "New Zealand", "ZA": "South Africa", "AR": "Argentina", "NO": "Norway", "DK": "Denmark", "FI": "Finland", "GR": "Greece", "IL": "Israel", "SG": "Singapore", "HK": "Hong Kong SAR China", "TW": "Taiwan", "419": "Latin America", "001": "world"}

type intlClass = func(name string, n int, call bool, mk func(ctx Ctx, a []V) (any, error)) (*value.Object, func(m string, this V) (any, error))

func (iso *Isolate) installSegmenter(class intlClass, rec func(kv ...any) V) {
	type segmenter struct {
		loc  localeTag
		gran string
	}
	type segments struct {
		s    *segmenter
		in   V
		ends []int // in code units
		word []bool
	}
	type segIter struct {
		s *segments
		i int
	}
	p, this := class("Segmenter", 0, false, func(ctx Ctx, a []V) (any, error) {
		t, err := iso.resolveLocale(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		o, err := iso.getOptions(ctx, arg(a, 1), false)
		if err != nil {
			return nil, err
		}
		o.str("localeMatcher", "", "lookup", "best fit")
		return &segmenter{t, o.str("granularity", "grapheme", "grapheme", "word", "sentence")}, o.err
	})
	sp, ip := iso.newObj(iso.objProto), iso.newObj(iso.shapes.IterProto)
	iso.method(p, "segment", 1, func(ctx Ctx, t V, a []V) (V, error) {
		x, err := this("segment", t)
		if err != nil {
			return V{}, err
		}
		s, err := ignition.ToStr(ctx, iso, arg(a, 0))
		if err != nil {
			return V{}, err
		}
		g := &segments{s: x.(*segmenter), in: str(s)}
		g.ends, g.word = segmentText(s, g.s.gran)
		o := iso.newObj(sp)
		o.Data = g
		return value.FromObject(o), nil
	})
	iso.method(p, "resolvedOptions", 0, func(_ Ctx, t V, _ []V) (V, error) {
		x, err := this("resolvedOptions", t)
		if err != nil {
			return V{}, err
		}
		s := x.(*segmenter)
		return rec("locale", s.loc.base(), "granularity", s.gran), nil
	})
	item := func(g *segments, i int) V {
		from := 0
		if i > 0 {
			from = g.ends[i-1]
		}
		kv := []any{"segment", slice(g.in, from, g.ends[i]), "index", from, "input", g.in}
		if g.s.gran == "word" {
			kv = append(kv, "isWordLike", g.word[i])
		}
		return rec(kv...)
	}
	iso.method(sp, "containing", 1, func(ctx Ctx, t V, a []V) (V, error) {
		g, ok := (*segments)(nil), false
		if t.Kind == value.KindObject {
			g, ok = t.Obj().Data.(*segments)
		}
		if !ok {
			return V{}, iso.incompatible("%SegmentsPrototype%.containing", t)
		}
		f, err := ignition.ToInt(ctx, iso, arg(a, 0))
		if err != nil || f < 0 || f >= float64(g.in.StrLen()) {
			return V{}, err
		}
		i, _ := slices.BinarySearch(g.ends, int(f)+1)
		return item(g, i), nil
	})
	iso.symMethod(sp, value.SymIterator, "[Symbol.iterator]", 0, func(_ Ctx, t V, _ []V) (V, error) {
		if t.Kind == value.KindObject {
			if g, ok := t.Obj().Data.(*segments); ok {
				o := iso.newObj(ip)
				o.Data = &segIter{s: g}
				return value.FromObject(o), nil
			}
		}
		return V{}, iso.incompatible("%SegmentsPrototype%[Symbol.iterator]", t)
	})
	iso.method(ip, "next", 0, func(_ Ctx, t V, _ []V) (V, error) {
		if t.Kind == value.KindObject {
			if it, ok := t.Obj().Data.(*segIter); ok {
				if it.i >= len(it.s.ends) {
					return ignition.IterResult(iso, V{}, true), nil
				}
				it.i++
				return ignition.IterResult(iso, item(it.s, it.i-1), false), nil
			}
		}
		return V{}, iso.incompatible("%SegmentIterator.prototype%.next", t)
	})
	iso.tag(ip, "Segmenter String Iterator")
}

// segmentText splits s and returns the ends of its segments in code units,
// and which hold words.
func segmentText(s, gran string) (ends []int, word []bool) {
	type ch struct {
		r rune
		w int
	}
	var l []ch
	for i := 0; i < len(s); {
		r, n := value.DecodeRune(s[i:])
		i += n
		w := 1
		if r > 0xffff {
			w = 2
		}
		l = append(l, ch{r, w})
	}
	extend := func(r rune) bool {
		return r == 0x200d || unicode.Is(unicode.M, r) || r >= 0xfe00 && r <= 0xfe0f || r >= 0x1f3fb && r <= 0x1f3ff || r >= 0xe0020 && r <= 0xe007f
	}
	pict := func(r rune) bool {
		return r >= 0x1f000 && r <= 0x1faff && !(r >= 0x1f1e6 && r <= 0x1f1ff) || r >= 0x2190 && r <= 0x2bff && unicode.Is(unicode.So, r) || r == 0xa9 || r == 0xae
	}
	flag := func(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
	hangul := func(a, b rune) bool {
		isL := func(r rune) bool { return r >= 0x1100 && r < 0x1160 }
		isV := func(r rune) bool { return r >= 0x1160 && r < 0x11a8 }
		isT := func(r rune) bool { return r >= 0x11a8 && r < 0x1200 }
		syl := func(r rune) bool { return r >= 0xac00 && r <= 0xd7a3 }
		lv := syl(a) && (a-0xac00)%28 == 0
		return isL(a) && (isL(b) || isV(b) || syl(b)) || (isV(a) || lv) && (isV(b) || isT(b)) || (isT(a) || syl(a)) && isT(b)
	}
	// cluster returns the end of the grapheme cluster at i.
	cluster := func(i int) int {
		j := i + 1
		if l[i].r == '\r' && j < len(l) && l[j].r == '\n' {
			return j + 1
		}
		if unicode.IsControl(l[i].r) {
			return j
		}
		if flag(l[i].r) && j < len(l) && flag(l[j].r) {
			j++
		}
		for j < len(l) {
			switch {
			case extend(l[j].r), hangul(l[j-1].r, l[j].r):
				j++
			case l[j-1].r == 0x200d && pict(l[j].r) && pict(l[i].r):
				j++
			default:
				return j
			}
		}
		return j
	}
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	cjk := func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Thai) }
	pos := 0
	for i := 0; i < len(l); {
		j := cluster(i)
		isWord := false
		switch gran {
		case "word":
			if letter(l[i].r) {
				isWord = true
				if cjk(l[i].r) {
					break
				}
				for j < len(l) {
					r := l[j].r
					if letter(r) && !cjk(r) {
						j = cluster(j)
						continue
					}
					mid := r == '\'' || r == '.' || r == '’' || r == ':' && unicode.IsLetter(l[j-1].r) || r == ',' && unicode.IsDigit(l[j-1].r)
					if mid && j+1 < len(l) && letter(l[j+1].r) && !cjk(l[j+1].r) && unicode.IsDigit(l[j-1].r) == unicode.IsDigit(l[j+1].r) && !(unicode.IsDigit(l[j-1].r) && r == ':') {
						j++
						continue
					}
					break
				}
			} else if l[i].r == ' ' {
				for j < len(l) && l[j].r == ' ' {
					j++
				}
			}
		case "sentence":
			for j = i; j < len(l); j++ {
				r := l[j].r
				if r == '\n' {
					j++
					break
				}
				if strings.ContainsRune(".!?。！？", r) {
					k := j + 1
					for k < len(l) && strings.ContainsRune(".!?。！？\"')”’", l[k].r) {
						k++
					}
					wide := r > 127
					if k >= len(l) || wide || value.IsSpace(l[k].r) {
						for k < len(l) && value.IsSpace(l[k].r) {
							k++
						}
						if k >= len(l) || r != '.' || !unicode.IsLower(l[k].r) {
							j = k
							break
						}
					}
				}
			}
		}
		for ; i < j; i++ {
			pos += l[i].w
		}
		ends, word = append(ends, pos), append(word, isWord)
	}
	return ends, word
}

func (iso *Isolate) installLocale(class intlClass, strs func([]string) V, rec func(kv ...any) V) {
	p, this := class("Locale", 1, false, func(ctx Ctx, a []V) (any, error) {
		v := arg(a, 0)
		if v.Kind != value.KindString && !v.IsObject() {
			return nil, iso.typeError("First argument to Intl.Locale constructor can't be empty or missing")
		}
		s := ""
		if v.Kind == value.KindObject {
			if l, ok := v.Obj().Data.(*localeData); ok {
				s = l.tag.String()
			}
		}
		if s == "" {
			var err error
			if s, err = ignition.ToStr(ctx, iso, v); err != nil {
				return nil, err
			}
		}
		o, err := iso.getOptions(ctx, arg(a, 1), true)
		if err != nil {
			return nil, err
		}
		bad := iso.throw("RangeError", "Incorrect locale information provided")
		t, ok := parseLocale(s)
		if !ok {
			return nil, bad
		}
		if x := o.str("language", ""); x != "" && o.err == nil {
			if len(x) < 2 || len(x) == 4 || len(x) > 8 || !isAlpha(x) {
				return nil, bad
			}
			t.lang = strings.ToLower(x)
		}
		if x := o.str("script", ""); x != "" && o.err == nil {
			if len(x) != 4 || !isAlpha(x) {
				return nil, bad
			}
			t.script = strings.ToUpper(x[:1]) + strings.ToLower(x[1:])
		}
		if x := o.str("region", ""); x != "" && o.err == nil {
			if !(len(x) == 2 && isAlpha(x) || len(x) == 3 && isDigits(x)) {
				return nil, bad
			}
			t.region = strings.ToUpper(x)
		}
		if v := o.raw("variants"); v.Kind != kindUndef && o.err == nil {
			var x string
			if x, o.err = ignition.ToStr(ctx, iso, v); o.err != nil {
				return nil, o.err
			}
			t.variants = nil
			posix := false
			for _, p := range strings.Split(strings.ToLower(x), "-") {
				if len(p) < 4 || len(p) > 8 || len(p) == 4 && !isDigits(p[:1]) || !validType(p) || slices.Contains(t.variants, p) {
					return nil, bad
				}
				if p == "posix" {
					if posix {
						return nil, bad
					}
					posix = true
					t.set("va", "posix")
					continue
				}
				t.variants = append(t.variants, p)
			}
			slices.Sort(t.variants)
		}
		for _, k := range [][2]string{{"calendar", "ca"}, {"collation", "co"}, {"firstDayOfWeek", "fw"}, {"hourCycle", "hc"}, {"caseFirst", "kf"}, {"numeric", "kn"}, {"numberingSystem", "nu"}} {
			switch k[0] {
			case "numeric":
				if b, ok := o.boolean("numeric"); ok {
					t.set("kn", map[bool]string{true: "", false: "false"}[b])
				}
				continue
			case "hourCycle":
				if x := o.str(k[0], "", "h11", "h12", "h23", "h24"); x != "" && o.err == nil {
					t.set("hc", x)
				}
				continue
			case "caseFirst":
				if x := o.str(k[0], "", "upper", "lower", "false"); x != "" && o.err == nil {
					t.set("kf", x)
				}
				continue
			}
			if x := o.str(k[0], ""); x != "" && o.err == nil {
				if k[0] == "firstDayOfWeek" {
					if d := map[string]string{"0": "sun", "1": "mon", "2": "tue", "3": "wed", "4": "thu", "5": "fri", "6": "sat", "7": "sun"}[x]; d != "" {
						x = d
					}
				}
				if !validType(x) {
					return nil, bad
				}
				t.set(k[1], strings.ToLower(x))
			}
		}
		return &localeData{t}, o.err
	})
	tag := func(m string, v V) (localeTag, error) {
		x, err := this(m, v)
		if err != nil {
			return localeTag{}, err
		}
		return x.(*localeData).tag, nil
	}
	get := func(name string, f func(t localeTag) V) {
		iso.getter(p, name, name, func(_ Ctx, v V, _ []V) (V, error) {
			t, err := tag(name, v)
			if err != nil {
				return V{}, err
			}
			return f(t), nil
		})
	}
	opt := func(s string) V {
		if s == "" {
			return V{}
		}
		return str(s)
	}
	key := func(k string) func(t localeTag) V {
		return func(t localeTag) V {
			v, ok := t.get(k)
			if !ok {
				return V{}
			}
			return str(v)
		}
	}
	get("baseName", func(t localeTag) V { return str(t.base()) })
	get("calendar", key("ca"))
	get("caseFirst", key("kf"))
	get("collation", key("co"))
	get("firstDayOfWeek", key("fw"))
	get("hourCycle", key("hc"))
	get("language", func(t localeTag) V { return str(t.lang) })
	get("numberingSystem", key("nu"))
	get("numeric", func(t localeTag) V { v, ok := t.get("kn"); return boolv(ok && v == "") })
	get("region", func(t localeTag) V { return opt(t.region) })
	get("script", func(t localeTag) V { return opt(t.script) })
	get("variants", func(t localeTag) V { return opt(strings.Join(t.variants, "-")) })
	method := func(name string, f func(t localeTag) V) {
		iso.method(p, name, 0, func(_ Ctx, v V, _ []V) (V, error) {
			t, err := tag(name, v)
			if err != nil {
				return V{}, err
			}
			return f(t), nil
		})
	}
	method("toString", func(t localeTag) V { return str(t.String()) })
	likely := map[string][2]string{"en": {"Latn", "US"}, "es": {"Latn", "ES"}, "fr": {"Latn", "FR"}, "de": {"Latn", "DE"}, "ja": {"Jpan", "JP"}, "zh": {"Hans", "CN"}, "ko": {"Kore", "KR"}, "it": {"Latn", "IT"}, "pt": {"Latn", "BR"}, "ru": {"Cyrl", "RU"}, "ar": {"Arab", "EG"}, "hi": {"Deva", "IN"}, "nl": {"Latn", "NL"}, "sv": {"Latn", "SE"}, "pl": {"Latn", "PL"}, "tr": {"Latn", "TR"}, "he": {"Hebr", "IL"}, "da": {"Latn", "DK"}, "fi": {"Latn", "FI"}, "uk": {"Cyrl", "UA"}, "vi": {"Latn", "VN"}, "th": {"Thai", "TH"}, "sr": {"Cyrl", "RS"}, "und": {"Latn", "US"}}
	mk := func(t localeTag) V {
		o := iso.newObj(p)
		o.Data = &localeData{t}
		return value.FromObject(o)
	}
	method("maximize", func(t localeTag) V {
		if l, ok := likely[t.lang]; ok {
			if t.lang == "und" {
				t.lang = "en"
			}
			if t.script == "" {
				t.script = l[0]
				if t.lang == "zh" && (t.region == "TW" || t.region == "HK" || t.region == "MO") {
					t.script = "Hant"
				}
			}
			if t.region == "" {
				t.region = l[1]
				if t.lang == "zh" && t.script == "Hant" {
					t.region = "TW"
				}
			}
		}
		return mk(t)
	})
	method("minimize", func(t localeTag) V {
		if l, ok := likely[t.lang]; ok {
			if t.script == l[0] {
				t.script = ""
			}
			if t.region == l[1] && t.script == "" {
				t.region = ""
			}
			if t.lang == "und" {
				t.lang = "en"
			}
		}
		return mk(t)
	})
	first := func(k string, def ...string) func(t localeTag) V {
		return func(t localeTag) V {
			if v, ok := t.get(k); ok && v != "" {
				return strs([]string{v})
			}
			return strs(def)
		}
	}
	method("getCalendars", first("ca", "gregory"))
	method("getCollations", first("co", "emoji", "eor"))
	method("getHourCycles", first("hc", "h12"))
	method("getNumberingSystems", first("nu", "latn"))
	method("getTextInfo", func(t localeTag) V {
		d := "ltr"
		if slices.Contains([]string{"ar", "he", "fa", "ur", "yi", "ps", "sd"}, t.lang) {
			d = "rtl"
		}
		return rec("direction", d)
	})
	method("getTimeZones", func(t localeTag) V {
		if t.region == "" {
			return V{}
		}
		l := map[string][]string{"US": {"America/Anchorage", "America/Chicago", "America/Denver", "America/Los_Angeles", "America/New_York", "America/Phoenix", "Pacific/Honolulu"}, "GB": {"Europe/London"}, "DE": {"Europe/Berlin"}, "JP": {"Asia/Tokyo"}, "IN": {"Asia/Kolkata"}, "CN": {"Asia/Shanghai"}, "TW": {"Asia/Taipei"}}[t.region]
		return strs(l)
	})
	method("getWeekInfo", func(t localeTag) V {
		d := 1
		if t.lang == "en" && (t.region == "US" || t.region == "") || slices.Contains([]string{"US", "CA", "JP", "IL", "BR", "MX", "IN"}, t.region) {
			d = 7
		}
		if v, ok := t.get("fw"); ok {
			if i := slices.Index([]string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, v); i >= 0 {
				d = i + 1
			}
		}
		return rec("firstDay", d, "weekend", iso.array([]V{value.Smi(6), value.Smi(7)}))
	})
}

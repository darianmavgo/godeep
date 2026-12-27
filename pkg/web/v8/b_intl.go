package v8

import (
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"godeep/pkg/web/v8/cldr"
	"godeep/pkg/web/v8/collate"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/words"
)

// Intl takes its language data from package cldr (b_intl_number.go,
// b_intl_date.go, b_intl_names.go). Still in English for every language: the
// long names of time zones. Collation is package collate.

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
	p = p[1:]
	if len(p) > 0 && len(p[0]) == 4 && isAlpha(p[0]) {
		t.script = strings.ToUpper(p[0][:1]) + p[0][1:]
		p = p[1:]
	}
	if len(p) > 0 && (len(p[0]) == 2 && isAlpha(p[0]) || len(p[0]) == 3 && isDigits(p[0])) {
		t.region = strings.ToUpper(p[0])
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
			slices.Sort(t.attrs)
			for len(sub) > 0 {
				key := sub[0]
				sub = sub[1:]
				if !isAlpha(key[1:]) {
					return t, false
				}
				var val []string
				for len(sub) > 0 && len(sub[0]) > 2 {
					val = append(val, sub[0])
					sub = sub[1:]
				}
				v := cldr.Type(key, strings.Join(val, "-"))
				if v == "true" {
					v = ""
				}
				if key == "rg" || key == "sd" {
					v = cldr.Subdivision(v)
				}
				if !slices.ContainsFunc(t.u, func(x [2]string) bool { return x[0] == key }) {
					t.u = append(t.u, [2]string{key, v})
				}
			}
			slices.SortFunc(t.u, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
		case "t":
			x, ok := transformed(sub)
			if !ok {
				return t, false
			}
			t.ext = append(t.ext, "t-"+x)
		default:
			t.ext = append(t.ext, k+"-"+strings.Join(sub, "-"))
		}
	}
	slices.Sort(t.ext)
	t.setTag(t.cldr().Canonical())
	return t, true
}

// transformed returns the canonical form of what follows -t- in a tag: a
// language tag, fields such as m0-prprname, or both.
func transformed(p []string) (string, bool) {
	field := func(s string) bool { return len(s) == 2 && isAlpha(s[:1]) && isDigits(s[1:]) }
	n := 0
	for n < len(p) && !field(p[n]) {
		n++
	}
	var out []string
	if n > 0 {
		t, ok := parseLocale(strings.Join(p[:n], "-"))
		if !ok {
			return "", false
		}
		out = append(out, strings.ToLower(t.base()))
	}
	var fields []string
	for p = p[n:]; len(p) > 0; p = p[n:] {
		for n = 1; n < len(p) && len(p[n]) > 2; n++ {
		}
		if n == 1 || !field(p[0]) {
			return "", false
		}
		fields = append(fields, p[0]+"-"+cldr.Type(p[0], strings.Join(p[1:n], "-")))
	}
	slices.Sort(fields)
	return strings.Join(append(out, fields...), "-"), true
}

func (t localeTag) cldr() cldr.Tag {
	return cldr.Tag{Lang: t.lang, Script: t.script, Region: t.region, Variants: t.variants}
}

func (t *localeTag) setTag(x cldr.Tag) {
	t.lang, t.script, t.region, t.variants = x.Lang, x.Script, x.Region, x.Variants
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
	if v.Kind() == kindUndef {
		return nil, nil
	}
	var out []string
	add := func(x V) error {
		s := ""
		if x.Kind() == value.KindObject {
			if l, ok := x.Obj().Data.(*localeData); ok {
				s = l.tag.String()
			}
		}
		if s == "" {
			if x.Kind() != value.KindString && !x.IsObject() {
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
	if v.Kind() == value.KindString {
		return out, add(v)
	}
	if v.Kind() == value.KindObject {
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

// available shortens a tag to a locale that there is data for.
func (t localeTag) available() (localeTag, bool) {
	t.variants = nil
	for _, f := range []func(){func() {}, func() { t.region = "" }, func() { t.script = "" }} {
		if f(); cldr.Supported(t.base()) {
			return t, true
		}
	}
	return t, false
}

func (iso *Isolate) resolveLocale(ctx Ctx, v V) (localeTag, error) {
	l, err := iso.localeList(ctx, v)
	for _, s := range l {
		t, _ := parseLocale(s)
		if t, ok := t.available(); ok {
			return t, err
		}
	}
	t, _ := parseLocale(iso.localeName())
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
	who string // the function that asks, for messages
	iso *Isolate
	ctx Ctx
	o   V
	err error
}

func (o *options) raw(key string) V {
	if o.err != nil || o.o.Kind() == kindUndef {
		return V{}
	}
	var v V
	v, o.err = ignition.GetV(o.ctx, o.iso, o.o, key)
	return v
}

func (o *options) str(key, def string, vals ...string) string {
	v := o.raw(key)
	if v.Kind() == kindUndef || o.err != nil {
		return def
	}
	var s string
	if s, o.err = ignition.ToStr(o.ctx, o.iso, v); o.err != nil {
		return def
	}
	if len(vals) > 0 && !slices.Contains(vals, s) {
		o.err = o.iso.throw("RangeError", "Value %s out of range for %s options property %s", s, o.who, key)
	}
	return s
}

// typ reads an option whose value is a type of a Unicode extension.
func (o *options) typ(key string) string {
	if v := o.raw(key); v.Kind() != kindUndef && o.err == nil {
		var s string
		if s, o.err = ignition.ToStr(o.ctx, o.iso, v); o.err != nil {
			return ""
		}
		if validType(s) {
			return strings.ToLower(s)
		}
		o.err = o.iso.throw("RangeError", "Invalid %s : %s", key, s)
	}
	return ""
}

func (o *options) boolean(key string) (val, ok bool) {
	v := o.raw(key)
	return v.Truthy(), v.Kind() != kindUndef
}

func (o *options) num(key string, lo, hi, def int) int {
	return o.checkNum(o.raw(key), key, lo, hi, def)
}

func (o *options) checkNum(v V, key string, lo, hi, def int) int {
	if v.Kind() == kindUndef || o.err != nil {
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
	o := &options{who: iso.intlWho, iso: iso, ctx: ctx, o: v}
	if v.Kind() != kindUndef && !v.IsObject() {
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

var unitNames = strings.Fields("acre bit byte celsius centimeter day degree fahrenheit fluid-ounce foot gallon gigabit gigabyte gram hectare hour inch kilobit kilobyte kilogram kilometer liter megabit megabyte meter microsecond mile mile-scandinavian milliliter millimeter millisecond minute month nanosecond ounce percent petabyte pound second stone terabit terabyte week yard year")

func (iso *Isolate) newNumFormat(ctx Ctx, locales, opts V) (*numFormat, error) {
	t, err := iso.resolveLocale(ctx, locales)
	if err != nil {
		return nil, err
	}
	o, err := iso.getOptions(ctx, opts, true)
	if err != nil {
		return nil, err
	}
	f := &numFormat{loc: t}
	o.str("localeMatcher", "", "lookup", "best fit")
	nu := o.typ("numberingSystem")
	f.nu = f.loc.numbering(nu)
	f.style = o.str("style", "decimal", "decimal", "percent", "currency", "unit")
	cur := o.raw("currency")
	if cur.Kind() != kindUndef && o.err == nil {
		f.currency, o.err = ignition.ToStr(ctx, iso, cur)
	}
	if o.err == nil && cur.Kind() != kindUndef && (len(f.currency) != 3 || !isAlpha(f.currency)) {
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
		if !slices.Contains(unitNames, a) || b != "" && !slices.Contains(unitNames, b) {
			return nil, iso.throw("RangeError", "Invalid unit argument for %s() '%s'", o.who, f.unit)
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
		lo = cldr.CurrencyDigits(f.currency)
		hi = lo
		if f.notation != "standard" {
			lo, hi = 0, 3
		}
	case "percent":
		hi = 0
	}
	f.readDigits(o, lo, hi)
	f.compact = o.str("compactDisplay", "short", "short", "long")
	f.grouping = "auto"
	if f.notation == "compact" {
		f.grouping = "min2"
	}
	if g := o.raw("useGrouping"); g.Kind() != kindUndef && o.err == nil {
		switch {
		case g.Kind() == value.KindBool && g.Bool():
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
					return nil, iso.throw("RangeError", "Value %s out of range for %s options property useGrouping", s, o.who)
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

// readDigits implements SetNumberFormatDigitOptions.
func (f *numFormat) readDigits(o *options, defMin, defMax int) {
	f.minInt = o.num("minimumIntegerDigits", 1, 21, 1)
	mnfd, mxfd := o.raw("minimumFractionDigits"), o.raw("maximumFractionDigits")
	mnsd, mxsd := o.raw("minimumSignificantDigits"), o.raw("maximumSignificantDigits")
	f.increment = o.num("roundingIncrement", 1, 5000, 1)
	if o.err == nil && !slices.Contains([]int{1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000, 2000, 2500, 5000}, f.increment) {
		o.err = o.iso.throw("RangeError", "roundingIncrement value is out of range.")
	}
	f.rounding = o.str("roundingMode", "halfExpand", "ceil", "floor", "expand", "trunc", "halfCeil", "halfFloor", "halfExpand", "halfTrunc", "halfEven")
	f.priority = o.str("roundingPriority", "auto", "auto", "morePrecision", "lessPrecision")
	f.zeros = o.str("trailingZeroDisplay", "auto", "auto", "stripIfInteger")
	if o.err != nil {
		return
	}
	if f.increment != 1 {
		defMax = defMin
	}
	hasSig := mnsd.Kind() != kindUndef || mxsd.Kind() != kindUndef
	hasFrac := mnfd.Kind() != kindUndef || mxfd.Kind() != kindUndef
	needSig, needFrac := hasSig || f.priority != "auto", true
	if f.priority == "auto" && (hasSig || !hasFrac && f.notation == "compact") {
		needFrac = false
	}
	if needSig {
		f.minSig = o.checkNum(mnsd, "minimumSignificantDigits", 1, 21, 1)
		f.maxSig = o.checkNum(mxsd, "maximumSignificantDigits", f.minSig, 21, 21)
	}
	f.minFrac, f.maxFrac = defMin, defMax
	switch {
	case needFrac && hasFrac:
		lo := o.checkNum(mnfd, "minimumFractionDigits", 0, 100, -1)
		hi := o.checkNum(mxfd, "maximumFractionDigits", 0, 100, -1)
		switch {
		case lo < 0:
			lo = min(defMin, hi)
		case hi < 0:
			hi = max(defMax, lo)
		case lo > hi && o.err == nil:
			o.err = o.iso.throw("RangeError", "maximumFractionDigits value is out of range.")
		}
		f.minFrac, f.maxFrac = lo, hi
	case !needFrac && !needSig:
		f.minFrac, f.maxFrac, f.minSig, f.maxSig, f.priority = 0, 0, 1, 2, "morePrecision"
	}
	if f.increment != 1 && o.err == nil {
		if f.maxSig > 0 {
			o.err = o.iso.typeError("roundingIncrement value is invalid.")
		} else if f.minFrac != f.maxFrac {
			o.err = o.iso.throw("RangeError", "maximumFractionDigits not equal to minimumFractionDigits")
		}
	}
}

// roundIncrement rounds a decimal string to a multiple of inc in its last
// digit kept.
func roundIncrement(d string, n, keep, inc int, neg bool, mode string) (string, int) {
	if d == "" {
		return d, n
	}
	x, _ := new(big.Int).SetString(d, 10)
	unit := big.NewInt(int64(inc))
	ten := func(k int) *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(k)), nil) }
	if s := len(d) - keep; s >= 0 {
		unit.Mul(unit, ten(s))
	} else {
		x.Mul(x, ten(-s))
	}
	q, r := new(big.Int).QuoRem(x, unit, new(big.Int))
	// What is left, as one digit and whether there is more after it, is
	// rounded as any number is.
	rest := "0"
	switch c := r.Lsh(r, 1).Cmp(unit); {
	case c == 0:
		rest = "5"
	case c > 0:
		rest = "6"
	case r.Sign() != 0:
		rest = "1"
	}
	t := "0" + q.String()
	t, _ = roundDecimal(t+rest, len(t), len(t), neg, mode)
	q.SetString(t, 10)
	s := q.Mul(q, big.NewInt(int64(inc))).String()
	if s == "0" {
		return "", 0
	}
	return s, len(s) - (keep - n)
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
	if v.Kind() == value.KindString {
		s := v.Str()
		s, neg = strings.CutPrefix(strings.TrimPrefix(s, "+"), "-")
		s, e, _ := strings.Cut(strings.ToLower(s), "e")
		a, b, _ := strings.Cut(s, ".")
		n, _ = strconv.Atoi(e)
		s = strings.TrimLeft(a+b, "0")
		return s, n + len(a) - (len(a+b) - len(s)), neg
	}
	if v.Kind() == value.KindBigInt {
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
	if byFrac && f.increment > 1 {
		d, n = roundIncrement(d, n, n+f.maxFrac, f.increment, neg, f.rounding)
	} else if byFrac {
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

// scaled rounds a number for its notation: it returns the digits, the
// exponent, and for the compact notation the size (10^mag) that picks its
// pattern.
func (f *numFormat) scaled(d string, n int, neg bool) (ip, fp string, exp, mag int) {
	zero := strings.Trim(d, "0") == ""
	shift := func(n int) int {
		switch {
		case zero:
		case f.notation == "scientific":
			return n - 1
		case f.notation == "engineering":
			return int(math.Floor(float64(n-1)/3)) * 3
		case f.notation == "compact":
			return f.compactShift(n - 1)
		}
		return 0
	}
	if t := strings.TrimLeft(d, "0"); !zero {
		n -= len(d) - len(t)
		d = t
	}
	exp = shift(n)
	ip, fp = f.digits(d, n-exp, neg)
	if f.notation != "standard" && !zero {
		// Rounding can make 999.9 a thousand.
		if i := strings.TrimLeft(ip, "0"); i != "" && len(i) > max(n-exp, 0) {
			if e := shift(n + 1); e != exp {
				exp = e
				ip, fp = f.digits(d, n-exp, neg)
			}
			n++
		}
	}
	return ip, fp, exp, n - 1
}

func (f *numFormat) parts(v V) []part { return f.text(v, false).parts() }

// text formats a number, or with approx one that is about that much.
func (f *numFormat) text(v V, approx bool) *numText {
	t := &numText{plural: "other"}
	neg, zero := false, false
	x := 0.0
	if v.Kind() != value.KindBigInt && v.Kind() != value.KindString {
		x = v.ToNumber()
	}
	compact := ""
	switch {
	case x != x:
		t.body = []part{{"nan", f.symbol("nan")}}
	case math.IsInf(x, 0):
		neg = x < 0
		t.body = []part{{"infinity", f.symbol("infinity")}}
	default:
		d, n, ng := decimal(v)
		neg = ng
		zero = strings.Trim(d, "0") == ""
		if f.style == "percent" {
			n += 2
		}
		ip, fp, exp, mag := f.scaled(d, n, neg)
		zero = strings.Trim(ip+fp, "0") == ""
		dec, sep := "decimal", "group"
		if f.style == "currency" {
			for k, s := range map[*string]string{&dec: "currencyDecimal", &sep: "currencyGroup"} {
				if f.loc.data().Get(cldr.Core, "n/"+f.nu+"/symbols/"+s) != "" {
					*k = s
				}
			}
		}
		key := "decimalFormat"
		if f.style == "currency" && f.display != "name" {
			key = "currencyFormat"
		} else if f.style == "percent" {
			key = "percentFormat"
		}
		t.body = f.group(ip, parseNumPattern(f.pattern("patterns/"+key)), f.symbol(sep))
		if fp != "" {
			t.body = append(t.body, part{"decimal", f.symbol(dec)}, part{"fraction", localDigits(fp, f.nu)})
		}
		switch f.notation {
		case "scientific", "engineering":
			t.exp = append(t.exp, part{"exponentSeparator", f.symbol("exponential")})
			if exp < 0 {
				t.exp = append(t.exp, part{"exponentMinusSign", f.symbol("minusSign")})
			}
			t.exp = append(t.exp, part{"exponentInteger", localDigits(strconv.Itoa(max(exp, -exp)), f.nu)})
			t.plural = f.loc.data().Plural(ip, fp, exp, false)
		case "compact":
			t.plural = f.loc.data().Plural(ip, fp, 0, false)
			if exp > 0 {
				compact = f.compactPattern(min(mag, 14), t.plural)
				t.plural = f.loc.data().Plural(ip, fp, exp, false)
			}
		default:
			t.plural = f.loc.data().Plural(ip, fp, 0, false)
		}
	}
	mode := strings.TrimSuffix(f.sign, " accounting")
	sign := rune(0)
	switch {
	case neg && (mode == "auto" || mode == "always" || (mode == "exceptZero" || mode == "negative") && !zero):
		sign = markMinus
	case !neg && (mode == "always" || mode == "exceptZero" && !zero && x == x):
		sign = markPlus
	}
	f.wrap(t, sign, approx, compact)
	return t
}

func (iso *Isolate) formatNumber(ctx Ctx, v, locales, opts V) (V, error) {
	f, err := iso.newNumFormat(ctx, locales, opts)
	if err != nil {
		return V{}, err
	}
	return str(joinPartList(f.parts(v))), nil
}

var decimalText = regexp.MustCompile(`^[-+]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE]([-+]?[0-9]+))?$`)

// intlNumber converts the argument of format, keeping decimal strings as they
// are, since they can be more precise than a number.
func (iso *Isolate) intlNumber(ctx Ctx, v V) (V, error) {
	x, err := ignition.ToPrimitive(ctx, iso, v, "number")
	if err != nil || x.Kind() == value.KindBigInt {
		return x, err
	}
	if x.Kind() == value.KindString {
		s := strings.TrimFunc(x.Str(), value.IsSpace)
		if m := decimalText.FindStringSubmatch(s); m != nil && len(m[1]) < 6 {
			return str(s), nil
		}
		if len(s) > 2 && s[0] == '0' && !strings.Contains(s, "_") {
			if b, ok := new(big.Int).SetString(s, 0); ok {
				return value.FromBigInt(b), nil
			}
		}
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
	digits                                                                  map[byte]string // fields with numbers of their own, once pat is known
	plain                                                                   bool            // made without any option that names a part of a date
	pat                                                                     string          // the date pattern, once it is known
	ranges                                                                  *cldr.Ranges    // the patterns for two dates, once they are known
}

func fixedZone(s string) (*time.Location, string, bool) {
	if len(s) < 3 || s[0] != '+' && s[0] != '-' {
		return nil, "", false
	}
	d := s[1:]
	if len(d) == 5 && d[2] == ':' {
		d = d[:2] + d[3:]
	}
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
		if _, id := cldr.Zone(n); id != "" {
			return id
		}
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
	{-330, -330}: "Asia/Calcutta", {-345, -345}: "Asia/Katmandu", {-360, -360}: "Asia/Dhaka", {-390, -390}: "Asia/Rangoon",
	{-420, -420}: "Asia/Bangkok", {-480, -480}: "Asia/Shanghai", {-540, -540}: "Asia/Tokyo", {-570, -570}: "Australia/Darwin",
	{-630, -570}: "Australia/Adelaide", {-600, -600}: "Australia/Brisbane", {-660, -600}: "Australia/Sydney",
	{-780, -720}: "Pacific/Auckland", {60, 60}: "Atlantic/Cape_Verde", {120, 120}: "America/Noronha",
	{180, 180}: "America/Sao_Paulo", {180, 120}: "America/Godthab", {210, 150}: "America/St_Johns", {240, 180}: "America/Halifax",
	{240, 240}: "America/Puerto_Rico", {300, 240}: "America/New_York", {300, 300}: "America/Bogota", {360, 300}: "America/Chicago",
	{360, 360}: "America/Mexico_City", {420, 360}: "America/Denver", {420, 420}: "America/Phoenix",
	{480, 420}: "America/Los_Angeles", {540, 480}: "America/Anchorage", {600, 600}: "Pacific/Honolulu",
}

// loadZone finds a time zone by any of its names, in any case. Its name is
// the one that ICU gives it.
func loadZone(s string) (*time.Location, string) {
	name, id := cldr.Zone(s)
	if name == "" || !value.IsASCII(s) {
		return nil, ""
	}
	if id == "Etc/UTC" || id == "Etc/GMT" {
		return time.UTC, "UTC"
	}
	z, err := time.LoadLocation(name)
	if err != nil {
		return nil, ""
	}
	return z, id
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
	f := &dateFormat{loc: t, ca: "gregory"}
	o.str("localeMatcher", "", "lookup", "best fit")
	f.ca = f.loc.calendar(o.typ("calendar"))
	f.nu = o.typ("numberingSystem")
	f.nu = f.loc.numbering(f.nu)
	h12, hasH12 := o.boolean("hour12")
	f.hc = o.str("hourCycle", "", "h11", "h12", "h23", "h24")
	tz := o.raw("timeZone")
	if o.err != nil {
		return nil, o.err
	}
	if tz.Kind() == kindUndef {
		f.zone, f.tz = iso.localZone(), iso.zoneName()
	} else {
		s, err := ignition.ToStr(ctx, iso, tz)
		if err != nil {
			return nil, err
		}
		if z, name, ok := fixedZone(s); ok {
			f.zone, f.tz = z, name
		} else if z, name := loadZone(s); z != nil {
			f.zone, f.tz = z, name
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
			return nil, iso.typeError("Invalid option : option")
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
	f.hc = f.loc.hourCycle(f.hc, h12, hasH12)
	f.h12 = f.hc == "h11" || f.hc == "h12"
	return f, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (f *dateFormat) zoneText(ms float64, style string) string {
	_, id := cldr.Zone(f.tz)
	s, digits := f.loc.data().ZoneName(id, time.UnixMilli(int64(ms)).In(f.zone), style)
	if digits {
		s = localDigits(s, f.nu)
	}
	return s
}

func (iso *Isolate) formatDate(ctx Ctx, ms float64, locales, opts V, required string) (V, error) {
	if math.IsNaN(ms) {
		return str("Invalid Date"), nil
	}
	def := required
	if required == "any" {
		def = "all"
	}
	f, err := iso.newDateFormat(ctx, locales, opts, required, def)
	if err != nil {
		return V{}, err
	}
	return str(joinPartList(f.parts(ms))), nil
}

// --- Collation ---

type collator struct {
	loc                               localeTag
	usage, sensitivity, caseFirst, co string
	numeric, punct                    bool
	order                             *collate.Order
	opt                               collate.Options
	bound                             V
}

func (c *collator) compare(a, b string) int {
	return c.order.Compare(a, b, c.opt)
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
	c := &collator{co: "default"}
	c.usage = o.str("usage", "sort", "sort", "search")
	o.str("localeMatcher", "", "lookup", "best fit")
	co := o.typ("collation")
	num, hasNum := o.boolean("numeric")
	first := o.str("caseFirst", "", "upper", "lower", "false")
	c.sensitivity = o.str("sensitivity", "variant", "base", "accent", "case", "variant")
	punct, hasPunct := o.boolean("ignorePunctuation")
	if o.err != nil {
		return nil, o.err
	}

	// A value of the tag counts, and stays in it, unless it is not one of the
	// service or an option says otherwise.
	pick := func(key, opt string, ok func(string) bool) string {
		v, has := t.get(key)
		if has && !ok(v) {
			t.unset(key)
			has = false
		}
		if opt != "" && ok(opt) {
			if has && v != opt {
				t.unset(key)
			}
			return opt
		}
		if has {
			return v
		}
		return ""
	}
	name := t.icu()
	types := collate.Types(name)
	co = pick("co", co, func(s string) bool { return slices.Contains(types, s) })
	if c.usage == "search" {
		co = "search"
		t.unset("co")
	} else if co != "" {
		c.co = co
	}
	kn, tagged := t.get("kn")
	if tagged && kn != "" && kn != "true" && kn != "false" {
		t.unset("kn")
		tagged = false
	} else if kn == "true" {
		t.set("kn", "")
	}
	c.numeric = tagged && kn != "false"
	if hasNum && num != c.numeric {
		t.unset("kn")
		c.numeric = num
	}
	c.order = collate.For(name, co)
	c.caseFirst = pick("kf", first, func(s string) bool { return s == "upper" || s == "lower" || s == "false" })
	if c.caseFirst == "" {
		c.caseFirst = map[byte]string{0: "false", 'u': "upper", 'l': "lower"}[c.order.CaseFirst]
	}
	if c.punct = punct; !hasPunct {
		c.punct = c.order.Shifted
	}
	c.loc = t
	c.opt = collate.Options{Strength: collate.Tertiary, CaseFirst: c.caseFirst[0], Numeric: c.numeric, Shifted: c.punct}
	switch c.sensitivity {
	case "base":
		c.opt.Strength = collate.Primary
	case "accent":
		c.opt.Strength = collate.Secondary
	case "case":
		c.opt.Strength, c.opt.Case = collate.Primary, true
	}
	return c, nil
}

// icu is the tag as ICU names its data, with the script if it says more than
// the language does (zh-TW: zh_Hant_TW).
func (t localeTag) icu() string {
	if m, ok := t.cldr().Maximize(); ok && t.script == "" {
		if d, ok := (cldr.Tag{Lang: t.lang}).Maximize(); ok && d.Script != m.Script {
			t.script = m.Script
		}
	}
	t.variants = nil
	return strings.ReplaceAll(t.base(), "-", "_")
}

func (iso *Isolate) localeCompare(ctx Ctx, a, b string, locales, opts V) (V, error) {
	if locales.Kind() != kindUndef || opts.Kind() != kindUndef {
		c, err := iso.newCollator(ctx, locales, opts)
		if err != nil {
			return V{}, err
		}
		return intv(c.compare(a, b)), nil
	}
	if iso.collation == nil {
		iso.collation = collate.For("en_US", "")
	}
	return intv(iso.collation.Compare(a, b, collate.Options{Strength: collate.Tertiary})), nil
}

// --- The namespace ---

func (iso *Isolate) installIntl() {
	in := iso.newObj(iso.objProto)
	iso.global.Define("Intl", value.FromObject(in), value.HiddenFlags)
	iso.tag(in, "Intl")
	iso.symbolID++
	iso.intlLegacy = &value.Symbol{ID: iso.symbolID, Desc: "IntlLegacyConstructedSymbol", Key: value.SymbolKeyPrefix + indexKey(int(iso.symbolID))}
	iso.shapes.Symbols[iso.intlLegacy.Key] = iso.intlLegacy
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
			l = slices.Clone(calendarIDs)
		case "collation":
			l = collate.AllTypes()
		case "currency":
			l = cldr.Currencies()
		case "numberingSystem":
			l = cldr.NumberingSystems()
		case "timeZone":
			l = append(slices.DeleteFunc(cldr.Zones(), func(z string) bool { return strings.HasPrefix(z, "Etc/U") || z == "Etc/GMT" || !strings.Contains(z, "/") }), "UTC")
		case "unit":
			l = append(l, unitNames...)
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
		legacy := name == "NumberFormat" || name == "DateTimeFormat"
		var f *value.Function
		made := "" // the type of what mk makes
		build := func(ctx Ctx, nt V, a []V) (V, error) {
			if nt.Kind() == kindUndef {
				nt = value.FromFunc(f)
			}
			o, err := iso.newFrom(ctx, nt, p)
			if err != nil {
				return V{}, err
			}
			iso.intlWho = full
			if o.Data, err = mk(ctx, a); err == nil {
				made = fmt.Sprintf("%T", o.Data)
			}
			return value.FromObject(o), err
		}
		f = &value.Function{Name: name, NParams: n, New: build, Strict: true, Realm: iso.realm()}
		iso.in.SetDefault(full, p)
		f.Native = func(ctx Ctx, this V, a []V) (V, error) {
			if !call {
				return V{}, iso.typeError("Constructor %s requires 'new'", full)
			}
			o, err := build(ctx, V{}, a)
			if err != nil || !legacy || this.Kind() != value.KindObject {
				return o, err
			}
			if ok, err := ignition.OrdinaryInstance(ctx, iso, value.FromFunc(f), this); !ok || err != nil {
				return o, err
			}
			if this.Obj().HasOwn(iso.intlLegacy.Key) {
				return V{}, iso.typeError("Cannot redefine property: IntlLegacyConstructedSymbol")
			}
			this.Obj().Define(iso.intlLegacy.Key, o, 0)
			return this, nil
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
					t, _ := parseLocale(s)
					if _, ok := t.available(); ok || name == "PluralRules" && cldr.PluralLocale(t.lang) != nil {
						out = append(out, s)
					}
				}
				return strs(out), nil
			})
		}
		zero, _ := mk(iso.curCtx(), nil)
		if zero != nil {
			made = fmt.Sprintf("%T", zero)
		}
		same := func(a any) bool { return a != nil && fmt.Sprintf("%T", a) == made }
		return p, func(m string, this V) (any, error) {
			if this.Kind() == value.KindObject && same(this.Obj().Data) {
				return this.Obj().Data, nil
			}
			if legacy && this.IsObject() {
				ctx := iso.curCtx()
				ok, err := ignition.OrdinaryInstance(ctx, iso, value.FromFunc(f), this)
				if err != nil {
					return nil, err
				}
				if ok {
					v, err := ignition.GetV(ctx, iso, this, iso.intlLegacy.Key)
					if err != nil {
						return nil, err
					}
					if v.Kind() == value.KindObject && same(v.Obj().Data) {
						return v.Obj().Data, nil
					}
				}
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
		if f.bound.Kind() == kindUndef {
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
			if arg(a, i).Kind() == kindUndef {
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
		l, _ := f.formatRange(s, e)
		return str(joinPartList(l)), nil
	})
	iso.method(np, "formatRangeToParts", 2, func(ctx Ctx, this V, a []V) (V, error) {
		f, s, e, err := nRange(ctx, "formatRangeToParts", this, a)
		if err != nil {
			return V{}, err
		}
		l, src := f.formatRange(s, e)
		return iso.partsArray(l, func(o *value.Object, i int) { o.Set("source", str(src[i])) }), nil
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
		kv := []any{"locale", f.loc.resolved("nu"), "numberingSystem", f.nu, "style", f.style}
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
		if v.Kind() != kindUndef {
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
		if f.bound.Kind() == kindUndef {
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
	dRange := func(ctx Ctx, name string, this V, a []V) ([]part, []string, error) {
		x, err := dThis(name, this)
		if err != nil {
			return nil, nil, err
		}
		if arg(a, 0).Kind() == kindUndef || arg(a, 1).Kind() == kindUndef {
			return nil, nil, iso.typeError("startDate or endDate cannot be undefined")
		}
		f := x.(*dateFormat)
		var t [2]float64
		for i := range t {
			if slot(a[i]) == nil {
				if t[i], err = ignition.ToNumber(ctx, iso, a[i]); err != nil {
					return nil, nil, err
				}
			}
		}
		if reflect.TypeOf(slot(a[0])) != reflect.TypeOf(slot(a[1])) {
			return nil, nil, iso.typeError("startDate and endDate must be of the same type")
		}
		for i := range t {
			if p := slot(a[i]); p != nil {
				f, t[i], err = iso.temporalFormat(x.(*dateFormat), p)
			} else {
				t[i], err = when(ctx, value.FromNumber(t[i]))
			}
			if err != nil {
				return nil, nil, err
			}
		}
		l, from := f.formatRange(t[0], t[1])
		return l, from, nil
	}
	iso.method(dp, "formatRange", 2, func(ctx Ctx, this V, a []V) (V, error) {
		l, _, err := dRange(ctx, "formatRange", this, a)
		return str(joinPartList(l)), err
	})
	iso.method(dp, "formatRangeToParts", 2, func(ctx Ctx, this V, a []V) (V, error) {
		l, from, err := dRange(ctx, "formatRangeToParts", this, a)
		if err != nil {
			return V{}, err
		}
		return iso.partsArray(l, func(o *value.Object, i int) { o.Set("source", str(from[i])) }), nil
	})
	iso.method(dp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := dThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		f := x.(*dateFormat)
		kv := []any{"locale", f.loc.resolved(slices.DeleteFunc([]string{"ca", "nu", "hc"}, func(k string) bool {
			v, ok := f.loc.get(k)
			return k == "hc" && v != f.hc || k == "ca" && (!ok || calendarID(v) != f.ca)
		})...), "calendar", f.ca, "numberingSystem", f.nu, "timeZone", f.tz}
		if f.hour != "" || f.timeStyle != "" {
			kv = append(kv, "hourCycle", f.hc, "hour12", f.h12)
		}
		if f.dateStyle+f.timeStyle == "" {
			kv = append(kv, f.resolvedParts()...)
		}
		return rec(append(kv, "dateStyle", f.dateStyle, "timeStyle", f.timeStyle)...), nil
	})

	// Collator
	cp, cThis := class("Collator", 0, true, func(ctx Ctx, a []V) (any, error) { return iso.newCollator(ctx, arg(a, 0), arg(a, 1)) })
	iso.getter(cp, "compare", "compare", func(_ Ctx, this V, _ []V) (V, error) {
		x, err := cThis("compare", this)
		if err != nil {
			return V{}, err
		}
		c := x.(*collator)
		if c.bound.Kind() == kindUndef {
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
		return rec("locale", c.loc.resolved("co", "kf", "kn"), "usage", c.usage, "sensitivity", c.sensitivity, "ignorePunctuation", c.punct, "collation", c.co, "numeric", c.numeric, "caseFirst", c.caseFirst), nil
	})

	// PluralRules
	type plural struct {
		loc   localeTag
		rules *cldr.Locale
		typ   string
		nf    *numFormat
	}
	pp, pThis := class("PluralRules", 0, false, func(ctx Ctx, a []V) (any, error) {
		l, err := iso.localeList(ctx, arg(a, 0))
		if err != nil {
			return nil, err
		}
		t, _ := parseLocale(iso.localeName())
		rules := t.data()
		for _, s := range l {
			x, _ := parseLocale(s)
			if y, ok := x.available(); ok {
				t, rules = y, y.data()
				break
			} else if d := cldr.PluralLocale(x.lang); d != nil {
				t, rules = localeTag{lang: x.lang}, d
				break
			}
		}
		o, err := iso.getOptions(ctx, arg(a, 1), true)
		if err != nil {
			return nil, err
		}
		r := &plural{loc: t, rules: rules, nf: &numFormat{loc: t, nu: "latn", grouping: "false", sign: "never", style: "decimal"}}
		o.str("localeMatcher", "", "lookup", "best fit")
		r.typ = o.str("type", "cardinal", "cardinal", "ordinal")
		r.nf.notation = o.str("notation", "standard", "standard", "scientific", "engineering", "compact")
		r.nf.compact = o.str("compactDisplay", "short", "short", "long")
		r.nf.readDigits(o, 0, 3)
		return r, o.err
	})
	sel := func(r *plural, v float64) string {
		if !finiteAll(v) {
			return "other"
		}
		d, n, _ := decimal(num(math.Abs(v)))
		ip, fp, exp, _ := r.nf.scaled(d, n, false)
		return r.rules.Plural(ip, fp, exp, r.typ == "ordinal")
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
		if arg(a, 0).Kind() == kindUndef || arg(a, 1).Kind() == kindUndef {
			return V{}, iso.typeError("Invalid argument")
		}
		s, err := ignition.ToNumber(ctx, iso, a[0])
		if err != nil {
			return V{}, err
		}
		e, err := ignition.ToNumber(ctx, iso, a[1])
		if err != nil {
			return V{}, err
		}
		if math.IsNaN(s) || math.IsNaN(e) {
			return V{}, iso.throw("RangeError", "Invalid argument")
		}
		r := x.(*plural)
		if r.typ == "ordinal" {
			return str(sel(r, e)), nil
		}
		return str(cldr.RangePlural(r.loc.lang, sel(r, s), sel(r, e))), nil
	})
	iso.method(pp, "resolvedOptions", 0, func(_ Ctx, this V, _ []V) (V, error) {
		x, err := pThis("resolvedOptions", this)
		if err != nil {
			return V{}, err
		}
		r := x.(*plural)
		cats := r.rules.Categories(r.typ == "ordinal")
		kv := []any{"locale", r.loc.base(), "type", r.typ, "notation", r.nf.notation}
		if r.nf.notation == "compact" {
			kv = append(kv, "compactDisplay", r.nf.compact)
		}
		kv = digits(r.nf, kv)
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
		if v.Kind() != kindUndef {
			if err := ignition.Iterate(ctx, iso, v, func(e V) error {
				if e.Kind() != value.KindString {
					return iso.typeError("Iterable yielded %s which is not a string", ignition.Describe2(e))
				}
				l = append(l, e.Str())
				return nil
			}); err != nil {
				return nil, err
			}
		}
		return listText(f.loc.data(), f.typ, f.style, l), nil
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
		nu             string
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
		nu := o.typ("numberingSystem")
		f := &relFormat{loc: t}
		f.nu = f.loc.numbering(nu)
		f.style = o.str("style", "long", "long", "short", "narrow")
		f.numeric = o.str("numeric", "always", "always", "auto")
		if o.err != nil {
			return nil, o.err
		}
		if f.nf, err = iso.newNumFormat(ctx, V{}, V{}); err == nil {
			f.nf.loc, f.nf.nu = f.loc, f.nu
		}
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
		key := "f/" + unit
		if f.style != "long" {
			key += "-" + f.style
		}
		d := f.loc.data()
		if f.numeric == "auto" {
			if s := d.Get(cldr.Core, key+"/relative/"+strconv.FormatFloat(v+0, 'g', -1, 64)); s != "" {
				return []part{{"literal", s}}, "", nil
			}
		}
		n := f.nf.text(num(math.Abs(v)), false)
		when := "/relativeTime/future/"
		if math.Signbit(v) {
			when = "/relativeTime/past/"
		}
		pre, suf := around(pluralOf(d, cldr.Core, key+when, n.plural), "literal")
		if pre == nil {
			return suf, "", nil
		}
		return tidyParts(pre, n.parts(), suf), unit, nil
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
		return rec("locale", f.loc.resolved("nu"), "style", f.style, "numeric", f.numeric, "numberingSystem", f.nu), nil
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
			if !ok || t.String() != t.base() {
				return bad()
			}
			code = t.String()
			name = languageName(f.loc.data(), t, f.style != "long", f.langDisplay == "dialect")
		case "region":
			if !(len(code) == 2 && isAlpha(code) || len(code) == 3 && isDigits(code)) {
				return bad()
			}
			code = strings.ToUpper(code)
			if name = f.loc.data().Get(cldr.Names, "rs/"+code); name == "" || f.style == "long" {
				name = f.loc.data().Get(cldr.Names, "r/"+code)
			}
		case "script":
			if len(code) != 4 || !isAlpha(code) {
				return bad()
			}
			code = strings.ToUpper(code[:1]) + strings.ToLower(code[1:])
			if name = f.loc.data().Get(cldr.Names, "sa/"+code); name == "" {
				name = f.loc.data().Get(cldr.Names, "s/"+code)
			}
		case "currency":
			if len(code) != 3 || !isAlpha(code) {
				return bad()
			}
			code = strings.ToUpper(code)
			if l := f.loc.data().List(cldr.Money, "s/"+code); len(l) > 1 {
				name = l[1]
				if f.style != "long" {
					g := numFormat{loc: f.loc, currency: code, display: map[string]string{"short": "symbol", "narrow": "narrowSymbol"}[f.style]}
					name = g.currencyText("other")
				}
			}
		case "calendar":
			if !validType(code) {
				return bad()
			}
			key := strings.ToLower(code)
			if k := map[string]string{"gregory": "gregorian", "ethioaa": "ethiopic-amete-alem", "islamicc": "islamic-civil"}[key]; k != "" {
				key = k
			}
			name = f.loc.data().Get(cldr.Names, "t/"+key)
		case "dateTimeField":
			key := map[string]string{"era": "era", "year": "year", "quarter": "quarter", "month": "month", "weekOfYear": "week", "weekday": "weekday", "day": "day", "dayPeriod": "dayperiod", "hour": "hour", "minute": "minute", "second": "second", "timeZoneName": "zone"}[code]
			if key == "" {
				return bad()
			}
			if f.style != "long" {
				key += "-" + f.style
			}
			name = f.loc.data().Get(cldr.Core, "f/"+key+"/dn")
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
	iso.installDurationFormat(class, rec)
	iso.installBreakIterator(class, rec)
	iso.installLocale(class, strs, rec)
}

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
		if t.Kind() == value.KindObject {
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
		if t.Kind() == value.KindObject {
			if g, ok := t.Obj().Data.(*segments); ok {
				o := iso.newObj(ip)
				o.Data = &segIter{s: g}
				return value.FromObject(o), nil
			}
		}
		return V{}, iso.incompatible("%SegmentsPrototype%[Symbol.iterator]", t)
	})
	iso.method(ip, "next", 0, func(_ Ctx, t V, _ []V) (V, error) {
		if t.Kind() == value.KindObject {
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
	letter := func(r rune) bool {
		return words.Of(r) != words.None || unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
	}
	cjk := func(r rune) bool { return words.Of(r) != words.None }
	pos := 0
	for i := 0; i < len(l); {
		j := cluster(i)
		isWord := false
		switch gran {
		case "word":
			if letter(l[i].r) {
				isWord = true
				if in := words.Of(l[i].r); in != words.None {
					// The whole run, whose words have no spaces between them.
					var run []rune
					for j = i; j < len(l) && (words.Of(l[j].r) == in || j > i && extend(l[j].r)); j++ {
						run = append(run, l[j].r)
					}
					start := i
					for _, end := range words.Split(run, in) {
						if end < len(run) && extend(run[end]) {
							continue
						}
						for ; i < start+end; i++ {
							pos += l[i].w
						}
						ends, word = append(ends, pos), append(word, true)
					}
					continue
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
		if v.Kind() != value.KindString && !v.IsObject() {
			return nil, iso.typeError("First argument to Intl.Locale constructor can't be empty or missing")
		}
		s := ""
		if v.Kind() == value.KindObject {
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
		given := func(key string) (string, bool) {
			v := o.raw(key)
			if v.Kind() == kindUndef || o.err != nil {
				return "", false
			}
			var s string
			s, o.err = ignition.ToStr(ctx, iso, v)
			return s, o.err == nil
		}
		if x, ok := given("language"); ok {
			if len(x) < 2 || len(x) == 4 || len(x) > 8 || !isAlpha(x) {
				return nil, bad
			}
			t.lang = strings.ToLower(x)
		}
		if x, ok := given("script"); ok {
			if len(x) != 4 || !isAlpha(x) {
				return nil, bad
			}
			t.script = strings.ToUpper(x[:1]) + strings.ToLower(x[1:])
		}
		if x, ok := given("region"); ok {
			if !(len(x) == 2 && isAlpha(x) || len(x) == 3 && isDigits(x)) {
				return nil, bad
			}
			t.region = strings.ToUpper(x)
		}
		if v := o.raw("variants"); v.Kind() != kindUndef && o.err == nil {
			var x string
			if x, o.err = ignition.ToStr(ctx, iso, v); o.err != nil {
				return nil, o.err
			}
			// ICU rejects a variants string longer than 179 bytes.
			if len(x) > 179 {
				return nil, bad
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
		t.setTag(t.cldr().Canonical())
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
			if x, ok := given(k[0]); ok {
				if k[0] == "firstDayOfWeek" {
					if d := map[string]string{"0": "sun", "1": "mon", "2": "tue", "3": "wed", "4": "thu", "5": "fri", "6": "sat", "7": "sun"}[x]; d != "" {
						x = d
					}
				}
				if !validType(x) {
					return nil, bad
				}
				if x = cldr.Type(k[1], strings.ToLower(x)); x == "true" {
					x = ""
				}
				t.set(k[1], x)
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
	mk := func(t localeTag) V {
		o := iso.newObj(p)
		o.Data = &localeData{t}
		return value.FromObject(o)
	}
	method("maximize", func(t localeTag) V {
		if x, ok := t.cldr().Maximize(); ok {
			t.setTag(x)
		}
		return mk(t)
	})
	method("minimize", func(t localeTag) V {
		t.setTag(t.cldr().Minimize())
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
	method("getCalendars", func(t localeTag) V {
		if v, ok := t.get("ca"); ok && v != "" {
			return strs([]string{v})
		}
		return strs(cldr.Calendars(t.usedIn()))
	})
	method("getCollations", first("co", "emoji", "eor"))
	method("getHourCycles", func(t localeTag) V {
		if v, ok := t.get("hc"); ok && v != "" {
			return strs([]string{v})
		}
		t.region = t.usedIn()
		return strs([]string{t.hourCycle("", false, false)})
	})
	method("getNumberingSystems", first("nu", "latn"))
	method("getTextInfo", func(t localeTag) V {
		d := "ltr"
		x, _ := t.cldr().Maximize()
		if slices.Contains([]string{"Adlm", "Arab", "Hebr", "Mand", "Nkoo", "Rohg", "Samr", "Syrc", "Thaa"}, x.Script) {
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
		iso8601 := func(d int) int { return (d+5)%7 + 1 } // from 1 for Sunday
		d, from, to := cldr.Week(t.usedIn())
		d = iso8601(d)
		var weekend []int
		for ; ; from = from%7 + 1 {
			if weekend = append(weekend, iso8601(from)); from == to {
				break
			}
		}
		slices.Sort(weekend)
		var off []V
		for _, d := range weekend {
			off = append(off, value.Smi(int32(d)))
		}
		if v, ok := t.get("fw"); ok {
			if i := slices.Index([]string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, v); i >= 0 {
				d = i + 1
			}
		}
		return rec("firstDay", d, "weekend", iso.array(off))
	})
}

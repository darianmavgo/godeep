package certview

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/cryptobyte/asn1"
	"golang.org/x/net/idna"
)

// cert is a certificate as it is written, also if nothing would accept it. Only one that
// can't be read isn't valid; then nothing but der counts.
type cert struct {
	der             []byte
	valid           bool
	version         int
	serial          []byte
	inner, outer    string // the algorithm of the signature, as in the certificate and beside it
	issuer, subject []rdn
	from, to        time.Time
	timed           bool
	spki            []byte
	extensions      []extension
	alt             *generalNames
	signature       []byte
}

type attribute struct {
	of    string // dotted
	tag   asn1.Tag
	value []byte
}

type rdn []attribute

type extension struct {
	of       string
	critical bool
	value    []byte
}

const relativeOID = asn1.Tag(13)

func read(der []byte) *cert {
	c := &cert{der: der}
	c.valid = c.parse()
	return c
}

func (c *cert) parse() bool {
	in := cryptobyte.String(c.der)
	var all, tbs, algorithm, v cryptobyte.String
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !in.Empty() || !all.ReadASN1(&tbs, asn1.SEQUENCE) || !all.ReadASN1Element(&algorithm, asn1.SEQUENCE) || !all.ReadASN1(&v, asn1.BIT_STRING) || !all.Empty() {
		return false
	}
	var ok bool
	if c.signature, _, ok = bits(v); !ok {
		return false
	}
	c.outer = algorithmName(algorithm)

	var version, serial, issuer, times, subject, spki cryptobyte.String
	var has bool
	c.version = 1
	if !tbs.ReadOptionalASN1(&version, &has, asn1.Tag(0).ContextSpecific().Constructed()) {
		return false
	}
	if has {
		var n int
		if !version.ReadASN1Integer(&n) || !version.Empty() || n < 1 || n > 2 {
			return false
		}
		c.version = n + 1
	}
	if !tbs.ReadASN1(&serial, asn1.INTEGER) || !tbs.ReadASN1Element(&algorithm, asn1.SEQUENCE) || !tbs.ReadASN1(&issuer, asn1.SEQUENCE) || !tbs.ReadASN1(&times, asn1.SEQUENCE) || !tbs.ReadASN1(&subject, asn1.SEQUENCE) || !tbs.ReadASN1Element(&spki, asn1.SEQUENCE) {
		return false
	}
	c.serial, c.inner, c.spki = serial, algorithmName(algorithm), spki
	if c.issuer, ok = readName(issuer); !ok {
		return false
	}
	if c.subject, ok = readName(subject); !ok {
		return false
	}
	var one, two bool
	c.from, one = readTime(&times)
	c.to, two = readTime(&times)
	if c.timed = one && two; !c.timed || !times.Empty() {
		return false
	}
	for _, n := range []asn1.Tag{1, 2} {
		if !tbs.SkipOptionalASN1(n.ContextSpecific()) {
			return false
		}
	}
	var list cryptobyte.String
	if !tbs.ReadOptionalASN1(&list, &has, asn1.Tag(3).ContextSpecific().Constructed()) || !tbs.Empty() {
		return false
	}
	return !has || c.readExtensions(list)
}

func (c *cert) readExtensions(in cryptobyte.String) bool {
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() || list.Empty() {
		return false
	}
	for !list.Empty() {
		var one, id, v cryptobyte.String
		var e extension
		if !list.ReadASN1(&one, asn1.SEQUENCE) || !one.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || !optionalBool(&one, &e.critical) || !one.ReadASN1(&v, asn1.OCTET_STRING) || !one.Empty() {
			return false
		}
		e.of, e.value = dotted(id), v
		c.extensions = append(c.extensions, e)
		if e.of == altName {
			if c.alt = readGeneralNames(v); c.alt == nil {
				return false
			}
		}
	}
	return true
}

func readTime(in *cryptobyte.String) (time.Time, bool) {
	var v cryptobyte.String
	var tag asn1.Tag
	if !in.ReadAnyASN1(&v, &tag) {
		return time.Time{}, false
	}
	s := string(v)
	switch tag {
	case asn1.UTCTime:
		if len(s) != 13 {
			return time.Time{}, false
		}
		if s[0] >= '5' {
			s = "19" + s
		} else {
			s = "20" + s
		}
	case asn1.GeneralizedTime:
	default:
		return time.Time{}, false
	}
	t, err := time.Parse("20060102150405Z", s)
	return t, err == nil
}

func readName(in cryptobyte.String) (list []rdn, ok bool) {
	for !in.Empty() {
		var set cryptobyte.String
		if !in.ReadASN1(&set, asn1.SET) {
			return nil, false
		}
		one, ok := readRDN(set)
		if !ok {
			return nil, false
		}
		list = append(list, one)
	}
	return list, true
}

func readRDN(in cryptobyte.String) (r rdn, ok bool) {
	for !in.Empty() {
		var pair, id, v cryptobyte.String
		var a attribute
		if !in.ReadASN1(&pair, asn1.SEQUENCE) || !pair.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || !pair.ReadAnyASN1(&v, &a.tag) || !pair.Empty() {
			return nil, false
		}
		a.of, a.value = dotted(id), v
		r = append(r, a)
	}
	return r, len(r) > 0
}

// bits is what a bit string holds, and how many bits at its end don't count.
func bits(v []byte) (b []byte, unused int, ok bool) {
	if len(v) == 0 || v[0] > 7 || len(v) == 1 && v[0] != 0 {
		return nil, 0, false
	}
	b, unused = v[1:], int(v[0])
	return b, unused, unused == 0 || b[len(b)-1]&(1<<unused-1) == 0
}

func arcs(b []byte) (list []uint64, ok bool) {
	var n uint64
	for i, c := range b {
		if n > 1<<56 || n == 0 && c == 0x80 {
			return nil, false
		}
		if n = n<<7 | uint64(c&0x7f); c&0x80 == 0 {
			list = append(list, n)
			n = 0
		} else if i == len(b)-1 {
			return nil, false
		}
	}
	return list, len(list) > 0
}

func join(list []uint64) string {
	var s []string
	for _, n := range list {
		s = append(s, strconv.FormatUint(n, 10))
	}
	return strings.Join(s, ".")
}

// dotted is an object identifier in numbers, or "" if it is none.
func dotted(b []byte) string {
	list, ok := arcs(b)
	if !ok {
		return ""
	}
	first := min(list[0]/40, 2)
	return join(append([]uint64{first, list[0] - 40*first}, list[1:]...))
}

func name(id string) string {
	if n := names[id]; n != "" {
		return n
	}
	return numeric(id)
}

func numeric(id string) string {
	if id == "" {
		return ""
	}
	return "OID." + id
}

func algorithmName(der cryptobyte.String) string {
	var in, id cryptobyte.String
	if !der.ReadASN1(&in, asn1.SEQUENCE) || !in.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) {
		return ""
	}
	return name(dotted(id))
}

func dump(b []byte) string { return dumpWith(b, ' ', '\n') }

func dumpWith(b []byte, between, line byte) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, len(b)*3)
	for i, c := range b {
		if out = append(out, digits[c>>4], digits[c&15]); i+1 == len(b) {
			break
		}
		if (i+1)%16 == 0 {
			out = append(out, line)
		} else {
			out = append(out, between)
		}
	}
	return string(out)
}

func ascii(b []byte) (string, bool) {
	for _, c := range b {
		if c >= 0x80 {
			return "", false
		}
	}
	return string(b), true
}

func wide(b []byte) (string, bool) {
	if len(b)%2 != 0 {
		return "", false
	}
	var u []uint16
	for i := 0; i < len(b); i += 2 {
		c := uint16(b[i])<<8 | uint16(b[i+1])
		if utf16.IsSurrogate(rune(c)) {
			return "", false
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u)), true
}

func widest(b []byte) (string, bool) {
	if len(b)%4 != 0 {
		return "", false
	}
	var s strings.Builder
	for i := 0; i < len(b); i += 4 {
		c := rune(uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3]))
		if !utf8.ValidRune(c) {
			return "", false
		}
		s.WriteRune(c)
	}
	return s.String(), true
}

func (a attribute) text() (string, bool) {
	switch a.tag {
	case asn1.PrintableString, asn1.UTF8String:
		return string(a.value), true
	case asn1.T61String:
		var s strings.Builder
		for _, c := range a.value {
			s.WriteRune(rune(c))
		}
		return s.String(), true
	case asn1.IA5String:
		return ascii(a.value)
	case asn1.Tag(28):
		return widest(a.value)
	case asn1.Tag(30):
		return wide(a.value)
	}
	return "", false
}

// field is a text of a certificate, or why there is none.
type field struct {
	text string
	is   int
}

const (
	there = iota
	missing
	failed
)

func (f field) String() string {
	switch f.is {
	case missing:
		return absent
	case failed:
		return broken
	}
	return f.text
}

func find(list []rdn, id string, last bool) field {
	if last {
		list = slices.Clone(list)
		slices.Reverse(list)
	}
	for _, r := range list {
		for _, a := range r {
			if a.of == id {
				s, ok := a.text()
				if !ok {
					return field{is: failed}
				}
				return field{text: s}
			}
		}
	}
	return field{is: missing}
}

// lines is a name with a line for each part, the most specific first.
func lines(list []rdn) field {
	if len(list) == 0 {
		return field{is: missing}
	}
	s := ""
	for _, r := range slices.Backward(list) {
		l := r.lines()
		if l == "" {
			return field{is: failed}
		}
		s += l
	}
	return field{text: s}
}

func (r rdn) lines() string {
	s := ""
	for _, a := range r {
		of := name(a.of)
		if of == "" {
			return ""
		}
		v := ""
		if a.tag == relativeOID {
			list, ok := arcs(a.value)
			if !ok {
				return ""
			}
			v = join(list)
		} else {
			var ok bool
			if v, ok = a.text(); !ok {
				return ""
			}
		}
		if a.of == commonName {
			v = readable(v)
		}
		s += of + " = " + v + "\n"
	}
	return s
}

// readable adds what a name in Punycode stands for.
func readable(s string) string {
	if _, ok := ascii([]byte(s)); !ok || !strings.Contains(strings.ToLower(s), "xn--") {
		return s
	}
	if u, err := idna.Display.ToUnicode(s); err == nil && u != s {
		return s + " (" + u + ")"
	}
	return s
}

// short is a name in one line as in RFC 2253.
func short(list []rdn) (string, bool) {
	types := map[string]string{commonName: "CN", "2.5.4.4": "SN", "2.5.4.6": "C", "2.5.4.7": "L", "2.5.4.8": "ST", "2.5.4.10": "O", "2.5.4.11": "OU", "2.5.4.42": "givenName", "1.2.840.113549.1.9.1": "emailAddress"}
	coded := func(b []byte) string { return strings.ToUpper(hex.EncodeToString(b)) }
	var parts []string
	for _, r := range slices.Backward(list) {
		var pairs []string
		for _, a := range r {
			of := types[a.of]
			if of == "" {
				if a.of == "" {
					return "", false
				}
				pairs = append(pairs, a.of+"=#"+coded(a.value))
				continue
			}
			raw := string(a.value)
			switch a.tag {
			case asn1.IA5String, asn1.PrintableString, asn1.T61String, asn1.UTF8String:
			default:
				var ok bool
				if raw, ok = a.text(); !ok {
					return "", false
				}
			}
			var v strings.Builder
			odd := false
			for i := range len(raw) {
				switch c := raw[i]; {
				case i == 0 && c == '#', (i == 0 || i == len(raw)-1) && c == ' ', strings.IndexByte(`,+"\<>;`, c) >= 0:
					v.WriteByte('\\')
					v.WriteByte(c)
				case c < 32 || c > 126:
					odd = true
					v.WriteString(`\` + coded([]byte{c}))
				default:
					v.WriteByte(c)
				}
			}
			if odd && a.tag == asn1.T61String {
				pairs = append(pairs, of+"=#"+coded(a.value))
			} else {
				pairs = append(pairs, of+"="+v.String())
			}
		}
		parts = append(parts, strings.Join(pairs, "+"))
	}
	return strings.Join(parts, ","), true
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// title is what the certificate is called.
func (c *cert) title() string {
	sum := hash(c.der)
	if !c.valid {
		return sum
	}
	if len(c.subject) > 0 {
		switch cn := find(c.subject, commonName, true); cn.is {
		case there:
			return cn.text
		case failed:
			return sum
		}
		if r := c.subject[0]; len(c.subject) == 1 && len(r) == 1 && r[0].of == trustAnchor && r[0].tag == relativeOID {
			if list, ok := arcs(r[0].value); ok {
				return names[trustAnchor] + "=" + join(list)
			}
		}
		if s, ok := short(c.subject); ok {
			return s
		}
		return sum
	}
	if c.alt != nil {
		for _, l := range [][]string{c.alt.dns, c.alt.mail} {
			if len(l) > 0 {
				return l[0]
			}
		}
	}
	return sum
}

// key is the public key: the numbers of an RSA key, else its bytes.
func (c *cert) key() string {
	in := cryptobyte.String(c.spki)
	var all, algorithm, id, v cryptobyte.String
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !all.ReadASN1(&algorithm, asn1.SEQUENCE) || !algorithm.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || !all.ReadASN1(&v, asn1.BIT_STRING) || !all.Empty() {
		return ""
	}
	if dotted(id) == "1.2.840.113549.1.1.1" {
		b, _, ok := bits(v)
		n, e := new(big.Int), new(big.Int)
		in := cryptobyte.String(b)
		var pair cryptobyte.String
		if ok && in.ReadASN1(&pair, asn1.SEQUENCE) && pair.ReadASN1Integer(n) && pair.ReadASN1Integer(e) && pair.Empty() {
			return "Modulus (" + strconv.Itoa(n.BitLen()) + " bits):\n  " + dump(n.Bytes()) + "\n\n  Public Exponent (" + strconv.Itoa(e.BitLen()) + " bits):\n  " + dump(e.Bytes())
		}
	}
	return dump(v)
}

func (c *cert) keyAlgorithm() string {
	in := cryptobyte.String(c.spki)
	var all, algorithm cryptobyte.String
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !all.ReadASN1Element(&algorithm, asn1.SEQUENCE) {
		return ""
	}
	return algorithmName(algorithm)
}

func address(b []byte) (string, bool) {
	a, ok := netip.AddrFromSlice(b)
	return a.String(), ok
}

// optionalBool reads a boolean that may be left out; cryptobyte's own wants a tag around it.
func optionalBool(in *cryptobyte.String, to *bool) bool {
	return !in.PeekASN1Tag(asn1.BOOLEAN) || in.ReadASN1Boolean(to)
}

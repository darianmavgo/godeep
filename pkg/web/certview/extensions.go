package certview

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/cryptobyte/asn1"
)

const (
	commonName  = "2.5.4.3"
	altName     = "2.5.29.17"
	trustAnchor = "1.3.6.1.5.5.7.25.3"
	netscape    = "2.16.840.1.113730.1."
)

// generalNames are names of all kinds, each kind in the order in which they came.
type generalNames struct {
	other     [][]byte
	mail, dns []string
	x400      [][]byte
	directory [][]rdn
	edi       [][]byte
	uris, ips []string
	ids       []string
}

func readGeneralNames(der []byte) *generalNames {
	in := cryptobyte.String(der)
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() {
		return nil
	}
	return listedNames(list)
}

func listedNames(in cryptobyte.String) *generalNames {
	g := &generalNames{}
	if in.Empty() {
		return nil
	}
	for !in.Empty() {
		if !g.read(&in) {
			return nil
		}
	}
	return g
}

func (g *generalNames) read(in *cryptobyte.String) bool {
	var v cryptobyte.String
	var tag asn1.Tag
	if !in.ReadAnyASN1(&v, &tag) {
		return false
	}
	text := func(to *[]string) bool {
		s, ok := ascii(v)
		*to = append(*to, s)
		return ok
	}
	whole := func(n asn1.Tag) asn1.Tag { return n.ContextSpecific().Constructed() }
	switch tag {
	case whole(0):
		g.other = append(g.other, v)
	case asn1.Tag(1).ContextSpecific():
		return text(&g.mail)
	case asn1.Tag(2).ContextSpecific():
		return text(&g.dns)
	case whole(3):
		g.x400 = append(g.x400, v)
	case whole(4):
		var list cryptobyte.String
		if !v.ReadASN1(&list, asn1.SEQUENCE) || !v.Empty() {
			return false
		}
		n, ok := readName(list)
		g.directory = append(g.directory, n)
		return ok
	case whole(5):
		g.edi = append(g.edi, v)
	case asn1.Tag(6).ContextSpecific():
		return text(&g.uris)
	case asn1.Tag(7).ContextSpecific():
		s, ok := address(v)
		g.ips = append(g.ips, s)
		return ok
	case asn1.Tag(8).ContextSpecific():
		g.ids = append(g.ids, name(dotted(v)))
	default:
		return false
	}
	return true
}

func (g *generalNames) lines() (string, bool) {
	var s strings.Builder
	say := func(key, value string) { s.WriteString(key + ": " + value + "\n") }
	for _, o := range g.other {
		in := cryptobyte.String(o)
		var id, v cryptobyte.String
		if !in.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || !in.ReadASN1(&v, asn1.Tag(0).ContextSpecific().Constructed()) || !in.Empty() {
			return "", false
		}
		say(name(dotted(id)), dump(v))
	}
	texts := func(key string, list []string) {
		for _, v := range list {
			say(key, v)
		}
	}
	dumps := func(key string, list [][]byte) {
		for _, v := range list {
			say(key, dump(v))
		}
	}
	texts("Email Address", g.mail)
	texts("DNS Name", g.dns)
	dumps("X.400 Address", g.x400)
	for _, n := range g.directory {
		l := lines(n)
		if l.is != there {
			return "", false
		}
		say("X.500 Name", l.text)
	}
	dumps("EDI Party Name", g.edi)
	texts("URI", g.uris)
	texts("IP Address", g.ips)
	texts("Registered OID", g.ids)
	return s.String(), true
}

// text is what the window has of e under its name.
func (c *cert) text(e extension) string {
	s := "Not Critical\n"
	if e.critical {
		s = "Critical\n"
	}
	v, ok := c.content(e)
	if !ok {
		return s + unknown
	}
	return s + v
}

func (c *cert) content(e extension) (string, bool) {
	switch e.of {
	case netscape + "1":
		return flags(e.value, "\n", "SSL Client Certificate", "SSL Server Certificate", "Email Certificate", "Code Signer", "", "SSL Certification Authority", "Email Certification Authority", "Code Signer")
	case netscape + "2", netscape + "3", netscape + "4", netscape + "6", netscape + "7", netscape + "8", netscape + "12", netscape + "13", netscape + "14":
		return ia5(e.value)
	case "2.5.29.15":
		s, ok := flags(e.value, "\n", "Signing", "Non-repudiation", "Key Encipherment", "Data Encipherment", "Key Agreement", "Certificate Signer", "CRL Signer", "Encipher Only", "Decipher Only")
		return s, ok && s != ""
	case "2.5.29.19":
		return constraints(e.value)
	case "2.5.29.37":
		return usages(e.value)
	case altName:
		return c.alt.lines()
	case "2.5.29.18":
		if g := readGeneralNames(e.value); g != nil {
			return g.lines()
		}
		return "", false
	case "2.5.29.14":
		in := cryptobyte.String(e.value)
		var v cryptobyte.String
		if !in.ReadASN1(&v, asn1.OCTET_STRING) || !in.Empty() {
			return "", false
		}
		return "Key ID: " + dump(v), true
	case "2.5.29.35":
		return authority(e.value)
	case "2.5.29.32":
		return policies(e.value)
	case "2.5.29.31":
		return revocations(e.value)
	case "1.3.6.1.5.5.7.1.1":
		return access(e.value)
	case "1.3.6.1.5.5.7.1.3":
		return statements(e.value)
	}
	return dump(e.value), true
}

// flags are the names of the bits that are set; one without a name mustn't be.
func flags(der []byte, between string, names ...string) (string, bool) {
	in := cryptobyte.String(der)
	var v cryptobyte.String
	if !in.ReadASN1(&v, asn1.BIT_STRING) || !in.Empty() {
		return "", false
	}
	return flagsOf(v, between, names...)
}

func flagsOf(v []byte, between string, names ...string) (string, bool) {
	b, _, ok := bits(v)
	if !ok {
		return "", false
	}
	var set []string
	for i, n := range names {
		if i/8 < len(b) && b[i/8]&(0x80>>(i%8)) != 0 {
			if n == "" {
				return "", false
			}
			set = append(set, n)
		}
	}
	return strings.Join(set, between), true
}

func ia5(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var v cryptobyte.String
	if !in.ReadASN1(&v, asn1.IA5String) || !in.Empty() {
		return "", false
	}
	return ascii(v)
}

func constraints(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var all, n cryptobyte.String
	var ca, limited bool
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !in.Empty() || !optionalBool(&all, &ca) || !all.ReadOptionalASN1(&n, &limited, asn1.INTEGER) || !all.Empty() {
		return "", false
	}
	depth := "unlimited"
	if limited {
		if len(n) == 2 && n[0] == 0 {
			n = n[1:]
		} else if len(n) != 1 || n[0] >= 0x80 {
			return "", false
		}
		depth = strconv.Itoa(int(n[0]))
	}
	if !ca {
		return "Is not a Certification Authority\n", true
	}
	return "Is a Certification Authority\nMaximum number of intermediate CAs: " + depth, true
}

func usages(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() || list.Empty() {
		return "", false
	}
	s := ""
	for !list.Empty() {
		var v cryptobyte.String
		if !list.ReadASN1(&v, asn1.OBJECT_IDENTIFIER) {
			return "", false
		}
		id := dotted(v)
		if n := names[id]; n != "" {
			s += n + " (" + numeric(id) + ")\n"
		} else {
			s += numeric(id) + "\n"
		}
	}
	return s, true
}

func authority(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var all, id, issuer, serial cryptobyte.String
	var hasID, hasIssuer, hasSerial bool
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !in.Empty() || !all.ReadOptionalASN1(&id, &hasID, asn1.Tag(0).ContextSpecific()) || !all.ReadOptionalASN1(&issuer, &hasIssuer, asn1.Tag(1).ContextSpecific().Constructed()) || !all.ReadOptionalASN1(&serial, &hasSerial, asn1.Tag(2).ContextSpecific()) || !all.Empty() || hasIssuer != hasSerial {
		return "", false
	}
	s := ""
	if hasID {
		s += "Key ID: " + dump(id) + "\n"
	}
	if hasIssuer {
		g := listedNames(issuer)
		if g == nil {
			return "", false
		}
		l, ok := g.lines()
		if !ok {
			return "", false
		}
		s += "Issuer: " + l + "\nSerial Number: " + dump(serial) + "\n"
	}
	return s, true
}

func policies(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() || list.Empty() {
		return "", false
	}
	s := ""
	for !list.Empty() {
		var one, id, more cryptobyte.String
		var has bool
		if !list.ReadASN1(&one, asn1.SEQUENCE) || !one.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || !one.ReadOptionalASN1(&more, &has, asn1.SEQUENCE) || !one.Empty() || has && more.Empty() {
			return "", false
		}
		if s += name(dotted(id)); !has {
			s += "\n"
			continue
		}
		s += ":\n"
		for !more.Empty() {
			var q, kind cryptobyte.String
			if !more.ReadASN1(&q, asn1.SEQUENCE) || !q.ReadASN1(&kind, asn1.OBJECT_IDENTIFIER) {
				return "", false
			}
			of := dotted(kind)
			s += "  " + name(of) + ":"
			text, ok := dump(q), true
			switch of {
			case "1.3.6.1.5.5.7.2.1":
				text, ok = ia5(q)
				text = "    " + text
			case "1.3.6.1.5.5.7.2.2":
				text, ok = notice(q)
			}
			if !ok {
				return "", false
			}
			s += text + "\n"
		}
	}
	return s, true
}

func notice(in cryptobyte.String) (string, bool) {
	var all, ref cryptobyte.String
	var has bool
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !in.Empty() || !all.ReadOptionalASN1(&ref, &has, asn1.SEQUENCE) {
		return "", false
	}
	s := ""
	if has {
		who, ok := shown(&ref)
		var numbers cryptobyte.String
		if !ok || !ref.ReadASN1(&numbers, asn1.SEQUENCE) {
			return "", false
		}
		var list []string
		for !numbers.Empty() {
			var n cryptobyte.String
			if !numbers.ReadASN1(&n, asn1.INTEGER) {
				return "", false
			}
			list = append(list, "#"+number(n))
		}
		s = who + " - " + strings.Join(list, ", ")
	}
	if !all.Empty() {
		text, ok := shown(&all)
		if !ok {
			return "", false
		}
		s += "\n    " + text
	}
	return s, all.Empty()
}

func number(b []byte) string {
	if len(b) > 0 && b[0] < 0x80 && (len(b) <= 8 || len(b) == 9 && b[0] == 0) {
		var n uint64
		for _, c := range b {
			n = n<<8 | uint64(c)
		}
		return strconv.FormatUint(n, 10)
	}
	return dump(b)
}

// shown is a DisplayText.
func shown(in *cryptobyte.String) (string, bool) {
	var v cryptobyte.String
	var tag asn1.Tag
	if !in.ReadAnyASN1(&v, &tag) {
		return "", false
	}
	switch tag {
	case asn1.IA5String:
		return ascii(v)
	case asn1.Tag(26): // VisibleString
		return string(v), !slices.ContainsFunc(v, func(c byte) bool { return c < 0x20 || c > 0x7e })
	case asn1.Tag(30):
		return wide(v)
	case asn1.UTF8String:
		return string(v), utf8.Valid(v)
	}
	return "", false
}

func revocations(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() || list.Empty() {
		return "", false
	}
	part := func(n asn1.Tag) asn1.Tag { return n.ContextSpecific().Constructed() }
	s := ""
	for !list.Empty() {
		var one, at, full, relative, why, issuer cryptobyte.String
		var hasAt, hasFull, hasRelative, hasWhy, hasIssuer bool
		if !list.ReadASN1(&one, asn1.SEQUENCE) || !one.ReadOptionalASN1(&at, &hasAt, part(0)) || !one.ReadOptionalASN1(&why, &hasWhy, asn1.Tag(1).ContextSpecific()) || !one.ReadOptionalASN1(&issuer, &hasIssuer, part(2)) || !one.Empty() || !hasAt && !hasIssuer {
			return "", false
		}
		if hasAt {
			if !at.ReadOptionalASN1(&full, &hasFull, part(0)) || !hasFull && !at.ReadOptionalASN1(&relative, &hasRelative, part(1)) || !at.Empty() || !hasFull && !hasRelative {
				return "", false
			}
		}
		if hasFull {
			g := listedNames(full)
			if g == nil {
				return "", false
			}
			l, ok := g.lines()
			if !ok {
				return "", false
			}
			s += l
		}
		if hasRelative {
			r, ok := readRDN(relative)
			l := r.lines()
			if !ok || l == "" {
				return "", false
			}
			s += l
		}
		if hasWhy {
			l, ok := flagsOf(why, ",", "Unused", "Key Compromise", "CA Compromise", "Affiliation Changed", "Superseded", "Cessation of Operation", "Certificate on Hold")
			if !ok {
				return "", false
			}
			s += l + "\n"
		}
		if hasIssuer {
			g := listedNames(issuer)
			if g == nil {
				return "", false
			}
			l, ok := g.lines()
			if !ok {
				return "", false
			}
			s += "Issuer: " + l
		}
	}
	return s, true
}

func access(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() || list.Empty() {
		return "", false
	}
	s := ""
	for !list.Empty() {
		var one, id cryptobyte.String
		g := &generalNames{}
		if !list.ReadASN1(&one, asn1.SEQUENCE) || !one.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || !g.read(&one) || !one.Empty() {
			return "", false
		}
		l, ok := g.lines()
		if !ok {
			return "", false
		}
		switch of := dotted(id); of {
		case "1.3.6.1.5.5.7.48.1":
			s += "OCSP Responder: " + l
		case "1.3.6.1.5.5.7.48.2":
			s += "CA Issuers: " + l
		default:
			s += name(of) + ": " + l
		}
	}
	return s, true
}

func statements(der []byte) (string, bool) {
	in := cryptobyte.String(der)
	var list cryptobyte.String
	if !in.ReadASN1(&list, asn1.SEQUENCE) || !in.Empty() {
		return "", false
	}
	s := ""
	for !list.Empty() {
		var one, id cryptobyte.String
		if !list.ReadASN1(&one, asn1.SEQUENCE) || !one.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) {
			return "", false
		}
		of := dotted(id)
		if s += name(of); !one.Empty() {
			if s += " = "; of == "0.4.0.1862.1.6" {
				var types cryptobyte.String
				if !one.ReadASN1(&types, asn1.SEQUENCE) || !one.Empty() || types.Empty() {
					return "", false
				}
				var all []string
				for !types.Empty() {
					if !types.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) {
						return "", false
					}
					all = append(all, name(dotted(id)))
				}
				s += strings.Join(all, ", ")
			} else {
				s += dump(one)
			}
		}
		s += "\n"
	}
	return s, true
}

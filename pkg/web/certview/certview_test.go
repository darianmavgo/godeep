package certview

import (
	"encoding/hex"
	"encoding/pem"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/cryptobyte/asn1"
)

// der is a certificate of Chromium's own tests (net/data/ssl/certificates).
func der(t testing.TB, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := pem.Decode(b); p != nil {
		return p.Bytes
	}
	return b
}

// What the fields are is from Chromium's x509_certificate_model_unittest.cc.
func TestChromiumsCertificates(t *testing.T) {
	const no = "Not Critical\n"
	for _, c := range []struct {
		file, title, subject, issuer string
		extensions                   int
		want                         [][2]string
	}{
		{"google.single.pem", "www.google.com", "CN = www.google.com\nO = Google Inc\nL = Mountain View\nST = California\nC = US\n", "CN = Thawte SGC CA\nO = Thawte Consulting (Pty) Ltd.\nC = ZA\n", 4, [][2]string{
			{"Certificate Basic Constraints", "Critical\nIs not a Certification Authority\n"},
			{"CRL Distribution Points", no + "URI: http://crl.thawte.com/ThawteSGCCA.crl\n"},
			{"Extended Key Usage", no + "TLS WWW Server Authentication (OID.1.3.6.1.5.5.7.3.1)\nTLS WWW Client Authentication (OID.1.3.6.1.5.5.7.3.2)\nNetscape International Step-Up (OID.2.16.840.1.113730.4.1)\n"},
			{"Authority Information Access", no + "OCSP Responder: URI: http://ocsp.thawte.com\nCA Issuers: URI: http://www.thawte.com/repository/Thawte_SGC_CA.crt\n"},
		}},
		{"ndn.ca.crt", "New Dream Network Certificate Authority", "emailAddress = support@dreamhost.com\nCN = New Dream Network Certificate Authority\nOU = Security\nO = New Dream Network, LLC\nL = Los Angeles\nST = California\nC = US\n", "", 0, nil},
		{"punycodetest.pem", "xn--wgv71a119e.com", "CN = xn--wgv71a119e.com (日本語.com)\n", "CN = xn--wgv71a119e.com (日本語.com)\n", -1, nil},
		{"subjectAltName_sanity_check.pem", "", "", "", 3, [][2]string{
			{"Certificate Subject Alternative Name", no + "OID.1.2.3.4: 0C 09 69 67 6E 6F 72 65 20 6D 65\nEmail Address: test@test.example\nDNS Name: test.example\nX.500 Name: CN = 127.0.0.3\n\nIP Address: 127.0.0.2\nIP Address: fe80::1\n"},
		}},
		{"policies_sanity_check.pem", "", "", "", 2, [][2]string{
			{"Certificate Policies", no + "OID.1.2.3.4.5\nOID.1.3.5.8.12:\n  Certification Practice Statement Pointer:    http://cps.example.com/foo\n  User Notice:Organization Name - #1, #2, #3, #4\n    Explicit Text Here\n  User Notice:\n    Explicit Text Two\n  User Notice:Organization Name Two - #42\n"},
		}},
		{"2029_globalsign_com_cert.pem", "", "", "", 9, [][2]string{
			{"Certificate Subject Key ID", no + "Key ID: 59 BC D9 69 F7 B0 65 BB C8 34 C5 D2 C2 EF 17 78\nA6 47 1E 8B"},
			{"Certification Authority Key ID", no + "Key ID: 8A FC 14 1B 3D A3 59 67 A5 3B E1 73 92 A6 62 91\n7F E4 78 30\n"},
			{"Authority Information Access", no + "CA Issuers: URI: http://secure.globalsign.net/cacert/SHA256extendval1.crt\n"},
			{"CRL Distribution Points", no + "URI: http://crl.globalsign.net/SHA256ExtendVal1.crl\n"},
			{"Certificate Basic Constraints", no + "Is not a Certification Authority\n"},
			{"Certificate Key Usage", "Critical\nSigning\nNon-repudiation\nKey Encipherment\nData Encipherment"},
			{"Extended Key Usage", no + "TLS WWW Server Authentication (OID.1.3.6.1.5.5.7.3.1)\nTLS WWW Client Authentication (OID.1.3.6.1.5.5.7.3.2)\n"},
			{"Certificate Policies", no + "OID.1.3.6.1.4.1.4146.1.1:\n  Certification Practice Statement Pointer:    http://www.globalsign.net/repository/\n"},
			{"Netscape Certificate Type", no + "SSL Client Certificate\nSSL Server Certificate"},
		}},
		{"foaf.me.chromium-test-cert.der", "", "", "", 5, [][2]string{{"Netscape Certificate Comment", no + "OpenSSL Generated Certificate"}}},
		{"diginotar_public_ca_2025.pem", "", "", "", 7, [][2]string{
			{"Authority Information Access", no + "OCSP Responder: URI: http://validation.diginotar.nl\n"},
			{"Certificate Basic Constraints", "Critical\nIs a Certification Authority\nMaximum number of intermediate CAs: 0"},
			{"Certificate Policies", no + "OID.2.16.528.1.1001.1.1.1.1.5.2.6.4:\n  Certification Practice Statement Pointer:    http://www.diginotar.nl/cps\n  User Notice:\n    Conditions, as mentioned on our website (www.diginotar.nl), are applicable to all our products and services.\n"},
		}},
		{"diginotar_cyber_ca.pem", "", "", "", 6, [][2]string{
			{"Certification Authority Key ID", no + "Key ID: A6 0C 1D 9F 61 FF 07 17 B5 BF 38 46 DB 43 30 D5\n8E B0 52 06\nIssuer: X.500 Name: CN = GTE CyberTrust Global Root\nOU = GTE CyberTrust Solutions, Inc.\nO = GTE Corporation\nC = US\n\n\nSerial Number: 01 A5\n"},
		}},
	} {
		b := der(t, c.file)
		x := read(b)
		if !x.valid {
			t.Errorf("%s can't be read", c.file)
			continue
		}
		is := func(what, got, want string) {
			if want != "" && got != want {
				t.Errorf("%s: %s is\n%q, not\n%q", c.file, what, got, want)
			}
		}
		is("the title", x.title(), c.title)
		is("the subject", lines(x.subject).String(), c.subject)
		is("the issuer", lines(x.issuer).String(), c.issuer)
		if c.extensions >= 0 && len(x.extensions) != c.extensions {
			t.Errorf("%s: %d extensions, not %d", c.file, len(x.extensions), c.extensions)
		}
		for _, w := range c.want {
			i := slices.IndexFunc(x.extensions, func(e extension) bool { return name(e.of) == w[0] })
			if i < 0 {
				t.Errorf("%s has no %s", c.file, w[0])
				continue
			}
			is(w[0], x.text(x.extensions[i]), w[1])
		}
	}
}

// What a certificate has besides its extensions, and how the page gets it.
func TestAbout(t *testing.T) {
	b := der(t, "google.single.pem")
	i := About([][]byte{b, der(t, "ndn.ca.crt")}, time.UTC)
	for key, want := range map[string]string{
		"title": "Certificate Viewer: www.google.com", "issued-cn": "www.google.com", "issued-o": "Google Inc", "issued-ou": "<Not Part Of Certificate>",
		"issuer-cn": "Thawte SGC CA", "issuer-o": "Thawte Consulting (Pty) Ltd.", "issuer-ou": "<Not Part Of Certificate>",
		"issue-date": "Friday, December 18, 2009 at 12:00:00\u202fAM", "expiry-date": "Sunday, December 18, 2011 at 11:59:59\u202fPM",
		"sha256": "f641c36cfef49bc071359ecf88eed9317b738b5989416ad401720c0a4e2e6352",
		"spki":   "23a55ce68ea1b20623de09e93fdf3bb03287ac737b27335b4307fe9ec4855c34",
	} {
		if got := i.General[key]; got != want {
			t.Errorf("%s is %q, not %q", key, got, want)
		}
	}
	if top := i.Hierarchy[0]; len(i.Hierarchy) != 1 || *top.Payload.Index != 1 || len(top.Children) != 1 || *top.Children[0].Payload.Index != 0 || top.Children[0].Label != "www.google.com" {
		t.Errorf("the hierarchy is %+v", i.Hierarchy)
	}
	var all []string
	var walk func([]Node, string)
	walk = func(l []Node, in string) {
		for _, n := range l {
			s := in + n.Label
			if n.Payload != nil {
				first, _, _ := strings.Cut(n.Payload.Val, "\n")
				all = append(all, s+" = "+first)
			}
			walk(n.Children, s+"/")
		}
	}
	walk(Fields(b, time.UTC)[0].Children[0].Children, "")
	want := `Version = Version 3
Serial Number = 2F:DF:BC:F6:AE:91:52:6D:0F:9A:A3:DF:40:34:3E:9A
Certificate Signature Algorithm = PKCS #1 SHA-1 With RSA Encryption
Issuer = CN = Thawte SGC CA
Validity/Not Before = 12/18/09, 12:00:00 AM UTC
Validity/Not After = 12/18/11, 11:59:59 PM UTC
Subject = CN = www.google.com
Subject Public Key Info/Subject Public Key Algorithm = PKCS #1 RSA Encryption
Subject Public Key Info/Subject's Public Key = Modulus (1024 bits):
Extensions/Certificate Basic Constraints = Critical
Extensions/CRL Distribution Points = Not Critical
Extensions/Extended Key Usage = Not Critical
Extensions/Authority Information Access = Not Critical
Certificate Signature Algorithm = PKCS #1 SHA-1 With RSA Encryption
Certificate Signature Value = 9F 43 CF 5B C4 50 29 B1 BF E2 B0 9A FF 6A 21 1D
SHA-256 Fingerprints/Certificate = f641c36cfef49bc071359ecf88eed9317b738b5989416ad401720c0a4e2e6352
SHA-256 Fingerprints/Public Key = 23a55ce68ea1b20623de09e93fdf3bb03287ac737b27335b4307fe9ec4855c34`
	if got := strings.ReplaceAll(strings.Join(all, "\n"), "\u202f", " "); got != want {
		t.Errorf("the fields are\n%s", got)
	}
	key := read(b).key()
	if !strings.HasPrefix(key, "Modulus (1024 bits):\n  E8 F9 86 0F 90 FA 86 D7 DF BD 72 26 B6 D7 44 02\n83 78") || !strings.HasSuffix(key, "3B B7 45\n\n  Public Exponent (17 bits):\n  01 00 01") {
		t.Errorf("the key is %q", key)
	}
	if v := read(der(t, "ndn.ca.crt")); v.version != 1 || dumpWith(v.serial, ':', ':') != "00:DB:B7:C6:06:47:AF:37:A2" {
		t.Errorf("version %d, serial number %X", v.version, v.serial)
	}
	const sum = "1d7a363ce12430881ec56c9cf1409c49c491043618e598c356e2959040872f5a"
	if i := About([][]byte{[]byte("bad\n")}, time.UTC); !i.Broken || i.General["sha256"] != sum || i.Hierarchy[0].Label != sum || len(i.General) != 2 {
		t.Errorf("what is no certificate gives %+v", i)
	}
}

// Extensions that Chromium's tests put into a certificate.
func TestExtensions(t *testing.T) {
	for _, c := range []struct{ of, der, want string }{
		{"2.5.29.32", "3027302506022a03301f301d06082b0601050507020230110c0f4578706c6963697420a12054657874", unknown},
		{"2.5.29.31", "30593057a02ba12930270603550403132" + "0696e6469726563742043524c20666f7220696e64697265637443524c20434133a228a4263024312230200603550" + "40b1319696e64697265637443524c204341332063524c497373756572",
			"CN = indirect CRL for indirectCRL CA3\nIssuer: X.500 Name: OU = indirectCRL CA3 cRLIssuer\n\n"},
		{"2.5.29.31", "303b301ba015a013a411300f310d300b0603550403130443524c3181020560301ca015a013a411300f310d300b0603550403130443524c328103079f80",
			"X.500 Name: CN = CRL1\n\nKey Compromise,CA Compromise\nX.500 Name: CN = CRL2\n\nUnused,Affiliation Changed,Superseded,Cessation of Operation,Certificate on Hold\n"},
		{"1.3.6.1.5.5.7.1.1", "3018301606032c0914810f666f6f406578616d706c652e636f6d", "OID.1.4.9.20: Email Address: foo@example.com\n"},
		{"1.3.6.1.5.5.7.1.3", "303f301506082b06010505070b02300906070400" + "8bec4901023008060604008e460101301c060604008e4601063012060704008e46010603060704008e46010602",
			"OID.1.3.6.1.5.5.7.11.2 = 30 09 06 07 04 00 8B EC 49 01 02\nETSI QcCompliance\nETSI QcType = ETSI qct-web, OID.0.4.0.1862.1.6.2\n"},
	} {
		b, err := hex.DecodeString(c.der)
		if err != nil {
			t.Fatal(err)
		}
		if got := (&cert{}).text(extension{of: c.of, value: b}); got != "Not Critical\n"+c.want {
			t.Errorf("%s is\n%q, not\n%q", name(c.of), got, c.want)
		}
	}
}

// Names of a subject, as Chromium's tests have them.
func TestNames(t *testing.T) {
	for _, c := range []struct{ der, title, lines string }{
		{"3010310e300c060355040316056120f62062", "", broken},
		{"3000", "", absent},
		{"301431123010" + "06082b06010505071903" + "0d0481fd5901", "trustAnchorID=32473.1", "trustAnchorID = 32473.1\n"},
		{"30123110300e" + "06082b06010505071903" + "0d0281fd", "1.3.6.1.5.5.7.25.3=#81FD", broken},
	} {
		b, _ := hex.DecodeString(c.der)
		n, ok := readName(b[2:])
		x := &cert{valid: true, subject: n}
		if !ok || x.title() != c.title && (c.title != "" || x.title() != hash(nil)) || lines(n).String() != c.lines {
			t.Errorf("%s: %t %q %q", c.der, ok, x.title(), lines(n))
		}
	}
	if _, ok := readName([]byte{0x31, 0}); ok {
		t.Error("a name with an empty part is read")
	}
}

func TestBrief(t *testing.T) {
	at := time.Date(2011, 4, 30, 15, 42, 7, 0, time.UTC)
	for zone, want := range map[*time.Location]string{
		time.UTC:                        "4/30/11, 3:42:07\u202fPM UTC",
		time.FixedZone("EDT", -4*3600):  "4/30/11, 11:42:07\u202fAM EDT",
		time.FixedZone("CST", 8*3600):   "4/30/11, 11:42:07\u202fPM GMT+8",
		time.FixedZone("+0530", 330*60): "4/30/11, 9:12:07\u202fPM GMT+5:30",
		time.FixedZone("-03", -3*3600):  "4/30/11, 12:42:07\u202fPM GMT-3",
		time.FixedZone("GMT", 0):        "4/30/11, 3:42:07\u202fPM GMT",
	} {
		if got := brief(at.In(zone)); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}

// Sites send what they like.
func FuzzFields(f *testing.F) {
	l, _ := os.ReadDir("testdata")
	for _, e := range l {
		if !e.IsDir() {
			f.Add(der(f, e.Name()))
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		Fields(b, time.UTC)
		About([][]byte{b}, time.UTC)
	})
}

func TestFile(t *testing.T) {
	chain := [][]byte{der(t, "google.single.pem"), der(t, "ndn.ca.crt")}
	p, rest := pem.Decode(File(chain, ".crt"))
	if p == nil || p.Type != "CERTIFICATE" || !slices.Equal(p.Bytes, chain[0]) || len(rest) > 0 {
		t.Error("the file in letters isn't the certificate")
	}
	if !slices.Equal(File(chain, ".DER"), chain[0]) {
		t.Error("the file in bytes isn't the certificate")
	}
	in := cryptobyte.String(File(chain, ".p7c"))
	var all, id, data, of, certs cryptobyte.String
	whole := asn1.Tag(0).ContextSpecific().Constructed()
	if !in.ReadASN1(&all, asn1.SEQUENCE) || !in.Empty() || !all.ReadASN1(&id, asn1.OBJECT_IDENTIFIER) || dotted(id) != "1.2.840.113549.1.7.2" || !all.ReadASN1(&data, whole) || !data.ReadASN1(&all, asn1.SEQUENCE) ||
		!all.SkipASN1(asn1.INTEGER) || !all.SkipASN1(asn1.SET) || !all.ReadASN1(&of, asn1.SEQUENCE) || !all.ReadASN1(&certs, whole) || !slices.Equal(certs, slices.Concat(chain...)) {
		t.Error("the file with the chain doesn't have it")
	}
}

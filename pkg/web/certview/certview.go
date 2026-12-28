// Package certview is what Chromium's certificate viewer (chrome://view-cert) shows of
// certificates: certificate_viewer_webui.cc and x509_certificate_model.cc in Go.
package certview

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/cryptobyte/asn1"
)

// Node is an item of the page's trees.
type Node struct {
	Label    string   `json:"label"`
	Payload  *Payload `json:"payload,omitempty"`
	Children []Node   `json:"children,omitempty"`
}

// Payload is the text of a field, or which certificate an item is.
type Payload struct {
	Val   string `json:"val,omitempty"`
	Index *int   `json:"index,omitempty"`
}

// Info is what the page starts with.
type Info struct {
	Broken    bool              `json:"isError"`
	General   map[string]string `json:"general"`
	Hierarchy []Node            `json:"hierarchy"`
}

// Title is the name of the window that shows the certificate der.
func Title(der []byte) string { return "Certificate Viewer: " + Name(der) }

// Name is what the certificate der is called.
func Name(der []byte) string { return read(der).title() }

// Texts are the page's own, by their names in it.
func Texts() map[string]string { return texts }

// About is what the page starts with for chain, the site's certificate first. Times are those of in.
func About(chain [][]byte, in *time.Location) Info {
	c := read(chain[0])
	i := Info{Broken: !c.valid, General: map[string]string{"title": Title(chain[0]), "sha256": hash(c.der)}}
	if c.valid {
		for key, f := range map[string]field{
			"issued-cn": find(c.subject, commonName, true), "issued-o": find(c.subject, "2.5.4.10", false), "issued-ou": find(c.subject, "2.5.4.11", false),
			"issuer-cn": find(c.issuer, commonName, true), "issuer-o": find(c.issuer, "2.5.4.10", false), "issuer-ou": find(c.issuer, "2.5.4.11", false),
		} {
			i.General[key] = f.String()
		}
		const friendly = "Monday, January 2, 2006 at 3:04:05\u202fPM"
		i.General["issue-date"], i.General["expiry-date"] = c.from.In(in).Format(friendly), c.to.In(in).Format(friendly)
		i.General["spki"] = hash(c.spki)
	}
	for n, der := range chain {
		i.Hierarchy = []Node{{Label: Name(der), Payload: &Payload{Index: &n}, Children: i.Hierarchy}}
	}
	return i
}

// Fields are those of the certificate der.
func Fields(der []byte, in *time.Location) []Node {
	c := read(der)
	leaf := func(label, val string) Node { return Node{Label: label, Payload: &Payload{Val: val}} }
	all := Node{Label: "Certificate"}
	prints := Node{Label: texts["fingerprints"], Children: []Node{leaf(texts["sha256"], hash(c.der))}}
	if c.valid {
		all.Children = []Node{
			leaf("Version", fmt.Sprint("Version ", c.version)),
			leaf("Serial Number", dumpWith(c.serial, ':', ':')),
			leaf("Certificate Signature Algorithm", c.outer),
			leaf("Issuer", lines(c.issuer).String()),
			{Label: "Validity", Children: []Node{leaf("Not Before", brief(c.from.In(in))), leaf("Not After", brief(c.to.In(in)))}},
			leaf("Subject", lines(c.subject).String()),
			{Label: "Subject Public Key Info", Children: []Node{leaf("Subject Public Key Algorithm", c.keyAlgorithm()), leaf("Subject's Public Key", c.key())}},
		}
		if len(c.extensions) > 0 {
			more := Node{Label: "Extensions"}
			for _, e := range c.extensions {
				more.Children = append(more.Children, leaf(name(e.of), c.text(e)))
			}
			all.Children = append(all.Children, more)
		}
		all.Children = append(all.Children, leaf("Certificate Signature Algorithm", c.inner), leaf("Certificate Signature Value", dump(c.signature)))
		prints.Children = append(prints.Children, leaf(texts["spki"], hash(c.spki)))
	}
	all.Children = append(all.Children, prints)
	return []Node{{Label: c.title(), Children: []Node{all}}}
}

// brief is a time as ICU writes it short, with its zone. Of the zones it has names only for
// those of the United States, in the English spoken there.
func brief(t time.Time) string {
	zone, off := t.Zone()
	american := true
	switch zone {
	case "UTC":
	case "EST", "EDT", "CST", "CDT", "MST", "MDT", "PST", "PDT", "AKST", "AKDT", "HST":
		american = off < 0 // China has a CST too
	default:
		american = false
	}
	if !american {
		if zone = "GMT"; off != 0 {
			sign := "+"
			if off < 0 {
				sign, off = "-", -off
			}
			zone += fmt.Sprint(sign, off/3600)
			if m := off / 60 % 60; m != 0 {
				zone += fmt.Sprintf(":%02d", m)
			}
		}
	}
	return t.Format("1/2/06, 3:04:05\u202fPM ") + zone
}

// File is what Export writes for the first of chain into a file with the ending ext: the
// certificate, or for ".p7c" the chain, and in letters unless ext says otherwise.
func File(chain [][]byte, ext string) []byte {
	switch strings.ToLower(ext) {
	case ".der":
		return chain[0]
	case ".p7c":
		return signedData(chain)
	}
	s := base64.StdEncoding.EncodeToString(chain[0])
	b := []byte("-----BEGIN CERTIFICATE-----\r\n")
	for l := range slices.Chunk([]byte(s), 64) {
		b = append(append(b, l...), "\r\n"...)
	}
	return append(b, "-----END CERTIFICATE-----\r\n"...)
}

// signedData is PKCS #7 with certificates and no signature.
func signedData(chain [][]byte) []byte {
	in := func(tag asn1.Tag, fn cryptobyte.BuilderContinuation) cryptobyte.BuilderContinuation {
		return func(b *cryptobyte.Builder) { b.AddASN1(tag, fn) }
	}
	none := func(*cryptobyte.Builder) {}
	whole := asn1.Tag(0).ContextSpecific().Constructed()
	b := cryptobyte.NewBuilder(nil)
	in(asn1.SEQUENCE, func(b *cryptobyte.Builder) {
		b.AddASN1ObjectIdentifier([]int{1, 2, 840, 113549, 1, 7, 2})
		in(whole, in(asn1.SEQUENCE, func(b *cryptobyte.Builder) {
			b.AddASN1Int64(1)
			in(asn1.SET, none)(b)
			in(asn1.SEQUENCE, func(b *cryptobyte.Builder) { b.AddASN1ObjectIdentifier([]int{1, 2, 840, 113549, 1, 7, 1}) })(b)
			in(whole, func(b *cryptobyte.Builder) {
				for _, c := range chain {
					b.AddBytes(c)
				}
			})(b)
			in(asn1.SET, none)(b)
		}))(b)
	})(b)
	return b.BytesOrPanic()
}

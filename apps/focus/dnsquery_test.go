//go:build !godeep

package focus

import (
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestAnswerAddrs(t *testing.T) {
	name := dnsmessage.MustNewName("x.com.")
	cname := dnsmessage.MustNewName("edge.example.net.")
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 7, Response: true})
	b.EnableCompression()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(b.StartQuestions())
	must(b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}))
	must(b.StartAnswers())
	h := func(n dnsmessage.Name) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: n, Class: dnsmessage.ClassINET, TTL: 60}
	}
	must(b.CNAMEResource(h(name), dnsmessage.CNAMEResource{CNAME: cname}))
	must(b.AResource(h(cname), dnsmessage.AResource{A: [4]byte{162, 159, 140, 229}}))
	must(b.AAAAResource(h(cname), dnsmessage.AAAAResource{AAAA: netip.MustParseAddr("2606:4700::1").As16()}))
	pkt, err := b.Finish()
	must(err)

	var p dnsmessage.Parser
	if _, err := p.Start(pkt); err != nil {
		t.Fatal(err)
	}
	got, err := answerAddrs(&p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].String() != "162.159.140.229" || got[1].String() != "2606:4700::1" {
		t.Fatalf("answers: %v", got)
	}
}

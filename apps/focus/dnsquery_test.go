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

func TestParseDNSServerList(t *testing.T) {
	raw := "192.168.1.1, 1.1.1.1; 0.0.0.0 :: fec0:0:0:ffff::1 fec0:0:0:ffff::2 2606:4700:4700::1111 not-an-ip ::ffff:8.8.8.8"
	got := parseDNSServerList(raw)
	want := []string{"192.168.1.1", "1.1.1.1", "2606:4700:4700::1111", "8.8.8.8"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Fatalf("got[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestMergeDNSServers(t *testing.T) {
	got := mergeDNSServers([]string{"192.168.1.1:53", "1.1.1.1:53", "", "192.168.1.1:53"})
	want := []string{"192.168.1.1:53", "1.1.1.1:53", "8.8.8.8:53", "9.9.9.9:53"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestAnswerNS(t *testing.T) {
	qName := dnsmessage.MustNewName("x.com.")
	ns1 := dnsmessage.MustNewName("a.r06.twtrdns.net.")
	ns2 := dnsmessage.MustNewName("b.r06.twtrdns.net.")
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 42, Response: true},
		Questions: []dnsmessage.Question{{Name: qName, Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET}},
		Answers: []dnsmessage.Resource{
			{Header: dnsmessage.ResourceHeader{Name: qName, Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET}, Body: &dnsmessage.NSResource{NS: ns1}},
			{Header: dnsmessage.ResourceHeader{Name: qName, Type: dnsmessage.TypeNS, Class: dnsmessage.ClassINET}, Body: &dnsmessage.NSResource{NS: ns2}},
		},
	}
	pkt, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	var p dnsmessage.Parser
	if _, err := p.Start(pkt); err != nil {
		t.Fatal(err)
	}
	got, err := answerNS(&p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a.r06.twtrdns.net", "b.r06.twtrdns.net"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v, want %v", got, want)
	}
}

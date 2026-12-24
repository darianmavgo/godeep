package gomium

import (
	"net/url"
	"strings"
	"testing"
)

func TestSafeAddress(t *testing.T) {
	for in, want := range map[string]string{
		"https://accounts.google.com/v3/signin/identifier?continue=https%3A%2F%2Fmail.google.com%2F&dsh=S285660358%3A1798069282913041&flowName=GlifWebSignIn&flowEntry=ServiceLogin": "accounts.google.com/v3/signin/identifier?flowName=GlifWebSignIn&flowEntry=ServiceLogin",
		"https://accounts.google.com/v3/signin/challenge/pwd?TL=AHnYTIr_1a&cid=2&Email=ada@example.org":                                                                              "accounts.google.com/v3/signin/challenge/pwd",
		"https://accounts.google.com/v3/signin/rejected?rrk=46&TL=secret":                                                                                                            "accounts.google.com/v3/signin/rejected?rrk=46",
		"https://accounts.google.com/v3/signin/_/AccountsSignInUi/data/batchexecute?rpcids=MI613e&f.sid=-812673&source-path=/v3/signin/identifier":                                   "accounts.google.com/v3/signin/_/AccountsSignInUi/data/batchexecute?rpcids=MI613e&source-path=/v3/signin/identifier",
		"https://accounts.google.com/u/ada@example.org/x":                                                                                                                            "accounts.google.com/u/…/x",
		"https://www.facebook.com/checkpoint/100004711223344/?next=/ada":                                                                                                             "www.facebook.com/checkpoint/…/",
		"https://accounts.google.com/AbCdEfGhIjKlMnOpQrStUvWxYzAbCdEfGhIjKl?rrk=ada@example.org":                                                                                     "accounts.google.com/…?rrk=…",
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := SafeAddress(u); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestSafeText(t *testing.T) {
	got := SafeText(`Error for ada@example.org at https://accounts.google.com/v3/signin/challenge/pwd?TL=AHnYTIr1a: token g.a000vAjk3-_9sdfkjh234kjsdf98 code 123456, phone 555 010 4477`)
	for _, private := range []string{"ada", "TL=", "g.a000", "123456", "555", "4477"} {
		if strings.Contains(got, private) {
			t.Errorf("%q has %q", got, private)
		}
	}
	if !strings.Contains(got, "accounts.google.com/v3/signin/challenge/pwd") {
		t.Errorf("%q lacks the step", got)
	}
}

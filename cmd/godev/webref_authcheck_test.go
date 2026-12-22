package godev

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"godeep/tools/webref"
)

func TestParseAuthCheckArgsDefaults(t *testing.T) {
	f, err := parseAuthCheckArgs(nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.email != "test@gmail.com" || f.user != "testuser" || f.outDir != "bin/webref/authcheck" || f.wait != 15*time.Second {
		t.Errorf("defaults: %+v", f)
	}
	if !reflect.DeepEqual(f.sites, []string{webref.AuthSiteGoogle, webref.AuthSiteGitHub}) {
		t.Errorf("default sites %v", f.sites)
	}
}

func TestParseAuthCheckArgsFlags(t *testing.T) {
	f, err := parseAuthCheckArgs([]string{"google", "--email", "probe@gmail.com", "--user=octo", "--out", "x", "--wait=3s",
		"--headful", "--no-chrome=false", "--json", "--via-go", "--ua", "chromium"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.sites, []string{webref.AuthSiteGoogle}) || f.email != "probe@gmail.com" || f.user != "octo" ||
		f.outDir != "x" || f.wait != 3*time.Second || !f.headful || f.noChrome || !f.asJSON || !f.viaGo || f.ua != "chromium" {
		t.Errorf("flags: %+v", f)
	}
}

func TestParseAuthCheckArgsRefusesSecrets(t *testing.T) {
	for _, a := range [][]string{{"--password", "x"}, {"--pass=x"}, {"--passwd", "x"}, {"--secret", "x"}} {
		_, err := parseAuthCheckArgs(a)
		if err == nil || !strings.Contains(err.Error(), "never types a password") {
			t.Errorf("%v: err = %v", a, err)
		}
	}
	for _, a := range [][]string{{"--email", "nope"}, {"--wait", "-1s"}, {"--bogus", "1"}, {"--email"}, {"bank"}} {
		if _, err := parseAuthCheckArgs(a); err == nil {
			t.Errorf("%v accepted", a)
		}
	}
}

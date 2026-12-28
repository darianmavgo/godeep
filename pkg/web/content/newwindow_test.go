package content

import (
	"strings"
	"testing"
)

// As ParseWindowFeatures and GetEnabledWindowFeatures of Chromium 162 have them.
func TestWindowFeatures(t *testing.T) {
	const whole = "menubar toolbar status scrollbars resizable"
	for in, want := range map[string]string{
		"":                                   whole,
		"noopener":                           whole + " noopener",
		"noreferrer":                         whole + " noopener",
		"noopener=0":                         whole,
		"width=300,height=200":               "width=300 height=200 resizable",
		"left = 5 , top=7px":                 "left=5 top=7 resizable",
		"popup":                              "resizable",
		"popup=no,width=300":                 "width=300 menubar toolbar status scrollbars resizable",
		"resizable=no":                       "",
		"location,menubar,status,scrollbars": whole,
		"screenX=-4 innerHeight=x":           "left=-4 height=0 resizable",
		"background,persistent":              "resizable background persistent",
	} {
		if got := strings.Join(windowFeatures(in), " "); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

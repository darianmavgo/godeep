package main

import "testing"

func TestDeviceCall(t *testing.T) {
	for _, s := range []string{"await navigator.credentials.get({publicKey})", "navigator\n .usb.requestDevice()", "new PaymentRequest(m, d)", "input.showPicker()", "window.print()", "getUserMedia({audio: true})", "new Notification('x')", "window.showOpenFilePicker()"} {
		if !deviceCall.MatchString(s) {
			t.Errorf("%q would run", s)
		}
	}
	for _, s := range []string{"navigator.userAgent", "document.fonts", "console.print()", "fetch('/x', {credentials: 'include'})"} {
		if deviceCall.MatchString(s) {
			t.Errorf("%q would be left out", s)
		}
	}
}

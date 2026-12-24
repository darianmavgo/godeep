package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// These areas are about what a page asks of the computer: windows of the
// operating system (passkeys, payment, files, printing, sharing) and real
// devices. A run mustn't open or reach any of that on the computer of whoever
// is using it, not even from a headless browser: the window for passkeys is
// Windows' own. Both browsers skip them, and the report says so.
var deviceAreas = []string{
	"accelerometer", "ambient-light", "bluetooth", "clipboard-apis", "contacts", "credential-management", "device-bound-session-credentials",
	"digital-credentials", "direct-sockets", "document-picture-in-picture", "eyedropper", "fedcm", "file-system-access", "gamepad",
	"generic-sensor", "geolocation", "geolocation-sensor", "gyroscope", "html-media-capture", "keyboard-lock", "keyboard-map",
	"magnetometer", "managed", "mediacapture-extensions", "mediacapture-handle", "mediacapture-image", "mediacapture-insertable-streams",
	"mediacapture-region", "mediacapture-streams", "mst-content-hint", "notifications", "orientation-event", "orientation-sensor",
	"payment-handler", "payment-method-basic-card", "payment-method-id", "payment-method-manifest", "payment-request",
	"presentation-api", "print", "push-api", "remote-playback", "screen-capture", "screen-details", "screen-wake-lock",
	"secure-payment-confirmation", "serial", "speech-api", "subapps", "vibration", "web-based-payment-handler", "web-install",
	"web-nfc", "web-otp", "web-share", "webauthn", "webhid", "webmidi", "webusb", "webxr", "window-management",
}

// The same, called by a test of another area.
var deviceCall = regexp.MustCompile(`\bnavigator\s*\.\s*(credentials|bluetooth|usb|hid|serial|contacts|xr|share|clipboard|wakeLock|geolocation|vibrate|getGamepads|requestMIDIAccess|registerProtocolHandler|mediaDevices)\b` +
	`|\b(getUserMedia|getDisplayMedia|getNoiseStream|enumerateDevices|show(Open|Save|Directory)(FilePicker|Picker)|showPicker|PaymentRequest|PublicKeyCredential|showNotification|requestPIN|EyeDropper|NDEFReader|SpeechSynthesisUtterance|SpeechRecognition)\b` +
	`|\bnew\s+Notification\b|\bNotification\s*\.\s*requestPermission\b|\b(window|self|contentWindow)\s*\.\s*print\s*\(`)

const gone = "" // in left: tests of the manifest whose source isn't there

// withoutDevices takes the tests out of a sample that would reach the
// computer itself, and counts them by area. suite is the suite's directory.
func withoutDevices(tests []test, suite string) (kept []test, left map[string]int, err error) {
	left = map[string]int{}
	for _, t := range tests {
		out := slices.Contains(deviceAreas, t.Area)
		if !out {
			out, err = callsDevices(suite, t.File)
			if errors.Is(err, fs.ErrNotExist) {
				left[gone]++ // what it would do can't be known
				continue
			}
			if err != nil {
				return nil, nil, err
			}
		}
		if out {
			left[t.Area]++
		} else {
			kept = append(kept, t)
		}
	}
	return kept, left, nil
}

var ownScript = regexp.MustCompile(`(?:<script[^>]*\ssrc\s*=\s*["']?|META:\s*script=)([^"'\s>?]+)`)

// callsDevices reads a test and the scripts that it includes.
func callsDevices(suite, file string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(suite, filepath.FromSlash(file)))
	if err != nil {
		return false, fmt.Errorf("a test that can't be read isn't run: %w", err)
	}
	if deviceCall.Match(b) {
		return true, nil
	}
	for _, m := range ownScript.FindAllSubmatch(b, -1) {
		src := string(m[1])
		if strings.Contains(src, "//") || strings.HasPrefix(src, "/resources/") {
			continue // the harness itself
		}
		if !strings.HasPrefix(src, "/") {
			src = file[:strings.LastIndex(file, "/")+1] + src
		}
		if b, err := os.ReadFile(filepath.Join(suite, filepath.FromSlash(src))); err == nil && deviceCall.Match(b) {
			return true, nil
		}
	}
	return false, nil
}

func reportDevices(w io.Writer, left map[string]int) {
	n := 0
	var names []string
	for a, k := range left {
		if a == gone {
			continue
		}
		n += k
		names = append(names, fmt.Sprintf("%s %d", a, k))
	}
	slices.Sort(names)
	fmt.Fprintf(w, "not measured, as the suite here doesn't have them: %d\n", left[gone])
	fmt.Fprintf(w, "not measured in either browser, as they can open windows of the system or reach real devices: %d (%s)\n", n, strings.Join(names, ", "))
}

package sh

import (
	"context"
	"strings"
	"time"
)

// testUSBHeadset plays to and listens to the headset on a USB port
// (xhci.Service.HeadsetTest). No headset is a skip: nothing to test.
func testUSBHeadset(ctx context.Context, env Env) error {
	type tester interface {
		Headsets() []string
		HeadsetTest(context.Context) (string, error)
	}
	if env.Dev == nil {
		return skipf("no device manager")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	for end := time.Now().Add(15 * time.Second); ; {
		for _, s := range env.Dev.List() {
			t, ok := s.Service.(tester)
			if !ok || len(t.Headsets()) == 0 {
				continue
			}
			note, err := t.HeadsetTest(ctx)
			if err != nil {
				return err
			}
			return passed{note}
		}
		if time.Now().After(end) {
			return skipf("no USB headset plugged in: %s", usbPorts(env))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// testUSBLink checks the network link to a computer on a USB-C cable, where
// this machine is the USB device (dwc3.Gadget.LinkTest). No computer is a
// skip.
func testUSBLink(ctx context.Context, env Env) error {
	type tester interface {
		LinkTest(context.Context) (string, error)
	}
	if env.Dev == nil {
		return skipf("no device manager")
	}
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	for end := time.Now().Add(15 * time.Second); ; {
		for _, s := range env.Dev.List() {
			t, ok := s.Service.(tester)
			if !ok {
				continue
			}
			note, err := t.LinkTest(ctx)
			if err != nil {
				return err
			}
			return passed{note}
		}
		if time.Now().After(end) {
			return skipf("no computer on a USB-C cable: %s", usbPorts(env))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// usbPorts is what the USB-C ports say, for a test that found nothing.
func usbPorts(env Env) string {
	var out []string
	for _, s := range env.Dev.List() {
		if l, ok := s.Service.(interface{ Devices() []string }); ok && (strings.HasPrefix(s.Name, "usb@") || strings.HasPrefix(s.Name, "usb-pd@")) {
			out = append(out, l.Devices()...)
		}
	}
	return strings.Join(out, "; ")
}

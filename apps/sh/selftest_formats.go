package sh

import (
	"godeep/pkg/web/content"
	webfetch "godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// playsAll gives a page of a self-test the mode of Google Chrome, which plays the
// H.264 and AAC that the test is of. The default mode is Chromium's, without them.
func playsAll(opts *content.Options) error {
	m, err := mode.Builtin().Mode("googlechrome159", mode.Platform())
	if err != nil {
		return err
	}
	if opts.Fetcher == nil {
		opts.Fetcher = &webfetch.Fetcher{}
	}
	opts.Fetcher.SetMode(m)
	return nil
}

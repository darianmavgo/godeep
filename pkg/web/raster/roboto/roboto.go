// Package roboto is the typeface of Gomium's own window, and of the rare
// letters of pages that only it has. Licence: LICENSE.txt.
package roboto

import _ "embed"

//go:embed Roboto-Regular.ttf
var TTF []byte

// Medium and Bold are its heavier weights, for windows only: Chromium's
// ui/webui/resources/roboto, still packed (pkg/woff2).
var (
	//go:embed Roboto-Medium.woff2
	Medium []byte
	//go:embed Roboto-Bold.woff2
	Bold []byte
)

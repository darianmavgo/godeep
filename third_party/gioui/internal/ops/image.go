// SPDX-License-Identifier: Unlicense OR MIT

package ops

import "image"

// ImageVersion is the handle of an image some of whose pixels have changed
// since the one with the handle Of, or since version N-1 of that.
type ImageVersion struct {
	Of    any
	N     uint64
	Parts []image.Rectangle // what has changed since then, from the image's top left
}

// VersionOf is the version that the handle of an image stands for.
func VersionOf(handle any) ImageVersion {
	if v, ok := handle.(*ImageVersion); ok {
		return *v
	}
	return ImageVersion{Of: handle}
}

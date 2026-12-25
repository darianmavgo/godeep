package content

import "strings"

// Whether H.264, HEVC and AAC play is a choice of who builds Chromium
// (proprietary_codecs): Google Chrome has them, a plain Chromium doesn't. Here
// they are values of the browser's mode, media.h264 and media.aac.

// barred reports whether a page of p's mode doesn't play codec, which is the
// name in a type ("avc1.42e01e") or that of a track ("mp4a"; MP3 in an MP4 is
// "mp3" there).
func (p *Page) barred(codec string) bool {
	if p == nil {
		return false
	}
	codec = strings.ToLower(codec)
	name, _, _ := strings.Cut(codec, ".")
	switch name {
	case "avc1", "avc3", "hvc1", "hev1":
		return !p.fetcher.Mode().Bool("media.h264")
	case "mp4a":
		return codec != "mp4a.69" && codec != "mp4a.6b" && !p.fetcher.Mode().Bool("media.aac")
	}
	return false
}

// barredType is barred for the types that Chromium knows only with these codecs.
func (p *Page) barredType(mime string) bool {
	return (mime == "audio/aac" || mime == "audio/x-m4a") && p.barred("mp4a") || (mime == "video/3gpp" || mime == "video/x-m4v") && p.barred("avc1")
}

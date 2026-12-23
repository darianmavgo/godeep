package content

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

// maxInflated is the most a page's DecompressionStream may make.
const maxInflated = 64 << 20

// squeeze compresses or decompresses in for the page's CompressionStream and
// DecompressionStream (Compression Standard): "gzip", "deflate" (zlib) or
// "deflate-raw".
func squeeze(compress bool, format string, in []byte) ([]byte, error) {
	if compress {
		var out bytes.Buffer
		var w io.WriteCloser
		switch format {
		case "gzip":
			w = gzip.NewWriter(&out)
		case "deflate":
			w = zlib.NewWriter(&out)
		case "deflate-raw":
			w, _ = flate.NewWriter(&out, flate.DefaultCompression)
		default:
			return nil, fmt.Errorf("unknown compression format %q", format)
		}
		if _, err := w.Write(in); err != nil {
			return nil, err
		}
		if err := w.Close(); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	}
	var r io.Reader
	var err error
	switch format {
	case "gzip":
		r, err = gzip.NewReader(bytes.NewReader(in))
	case "deflate":
		r, err = zlib.NewReader(bytes.NewReader(in))
	case "deflate-raw":
		r = flate.NewReader(bytes.NewReader(in))
	default:
		err = fmt.Errorf("unknown compression format %q", format)
	}
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(r, maxInflated+1))
	if err == nil && len(out) > maxInflated {
		err = errors.New("the decompressed data is too large")
	}
	return out, err
}

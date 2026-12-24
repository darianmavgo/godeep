package fetch

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
)

// local answers a request for a file: URL, or for a part of it ("bytes=0-99"),
// so that a film needn't be in memory whole.
func (f *Fetcher) local(ctx context.Context, u *url.URL, span string) (*Response, error) {
	name := u.Path
	if len(name) > 2 && name[0] == '/' && name[2] == ':' {
		name = name[1:] // /C:/...
	}
	open := f.OpenLocal
	if open == nil {
		open = func(_ context.Context, name string) (fs.File, error) { return os.Open(name) }
	}
	file, err := open(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	defer file.Close()
	res := &Response{URL: u.String(), StatusCode: http.StatusOK, Header: http.Header{}}
	st, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	var from, to int64
	if n, _ := fmt.Sscanf(span, "bytes=%d-%d", &from, &to); n == 2 && from >= 0 && from <= to && from < st.Size() {
		n := min(to, st.Size()-1) - from + 1
		var part io.Reader
		if at, ok := file.(io.ReaderAt); ok {
			part = io.NewSectionReader(at, from, n)
		} else if s, ok := file.(io.ReadSeeker); ok {
			if _, err := s.Seek(from, io.SeekStart); err != nil {
				return nil, fmt.Errorf("fetch: %w", err)
			}
			part = s
		}
		if part != nil {
			res.Body = make([]byte, n)
			if _, err := io.ReadFull(part, res.Body); err != nil {
				return nil, fmt.Errorf("fetch: %w", err)
			}
			res.StatusCode = http.StatusPartialContent
			res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, from+n-1, st.Size()))
			res.Header.Set("ETag", fmt.Sprintf(`"%x"`, st.ModTime().UnixNano()))
			return res, nil
		}
	}
	if res.Body, err = io.ReadAll(file); err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	res.Header.Set("Content-Type", http.DetectContentType(res.Body))
	return res, nil
}

package fetch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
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
	res.onFile = fileHeader(name, st.ModTime())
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
	if res.onFile["Content-Type"] == nil {
		res.onFile.Set("Content-Type", sniffed(res.Body))
	}
	return res, nil
}

func (f *Fetcher) file(ctx context.Context, r Request, u *url.URL) (*Response, error) {
	if f.ReadLocal == nil {
		return f.local(ctx, u, r.Header.Get("Range"))
	}
	b, err := f.ReadLocal(ctx, u.Path)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	res := &Response{URL: u.String(), StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {http.DetectContentType(b)}}, Body: b, onFile: fileHeader(u.Path, time.Time{})}
	if res.onFile["Content-Type"] == nil {
		res.onFile.Set("Content-Type", sniffed(b))
	}
	return res, nil
}

// heldFile is file, held for the developer tools if they want that.
func (f *Fetcher) heldFile(ctx context.Context, r Request, method string, u *url.URL) (*Response, error) {
	c := f.newChain(ctx, r)
	if c == nil {
		return f.file(ctx, r, u)
	}
	asked, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if asked.Header = f.fileRequest(ctx, r, u); asked.Header.Get("Referer") == "" {
		asked.Header.Del("Referer")
	}
	mode, dest := strings.ToLower(strings.TrimSpace(r.Mode)), strings.ToLower(strings.TrimSpace(r.Dest))
	meta := reqMeta{mode: mode, dest: dest, priority: r.Priority, policy: r.Policy, isTopLevelNav: (mode == "" || mode == "navigate") && dest != "iframe"}
	c.begin(asked, meta, urgency(cmp.Or(r.Priority, dest), f.Mode()))
	most := int64(f.MaxBody())
	sent, resp, err := c.ask(asked, func(*url.URL) string { return "" }, nil, most)
	var res *Response
	if err == nil && resp == nil {
		if sent.URL.Scheme != "file" { // only files are read here
			return nil, errors.New("net::ERR_INVALID_URL")
		}
		if res, err = f.file(ctx, r, u); err == nil {
			resp = &http.Response{Status: "200 OK", StatusCode: http.StatusOK, Header: res.onFile.Clone(), Body: io.NopCloser(bytes.NewReader(res.Body)), ContentLength: int64(len(res.Body)), Request: asked}
		}
		resp, err = c.answered(asked, sent, resp, headerOf(resp), err, most)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if !c.altered {
		return res, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err == nil && int64(len(b)) > most {
		err = ErrTooLong
	}
	if err != nil {
		return nil, err
	}
	out := &Response{URL: u.String(), StatusCode: resp.StatusCode, Header: resp.Header, Body: b, altered: true}
	if _, out.StatusText, _ = strings.Cut(resp.Status, " "); out.StatusCode >= 400 {
		return out, &StatusError{URL: out.URL, Status: out.StatusCode}
	}
	return out, nil
}

// fileRequest is what the developer tools show as the headers of a request for a file,
// which are for nobody.
func (f *Fetcher) fileRequest(ctx context.Context, r Request, u *url.URL) http.Header {
	m := f.Mode()
	dest, mode := strings.ToLower(r.Dest), strings.ToLower(r.Mode)
	if dest == "" && (mode == "" || mode == "navigate") {
		dest = "document"
	}
	if dest == "document" || inFrame(dest) {
		h := f.NavigationHeaders(ctx, r, u)
		wants, screen := f.hintsWith(ctx, u, reqMeta{isTopLevelNav: dest == "document", mode: "navigate", dest: dest})
		applyClientHints(ctx, h, true, m, wants, screen)
		h.Del("User-Agent")
		if dest == "document" {
			h.Del("Upgrade-Insecure-Requests")
		}
		return h
	}
	h := r.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	f.identify(ctx, h, m)
	switch dest {
	case "style":
		setDefault(h, "Accept", "text/css,*/*;q=0.1")
	case "image":
		setDefault(h, "Accept", f.AcceptImage())
	default:
		setDefault(h, "Accept", "*/*")
	}
	if h.Get("Referer") == "" {
		h["Referer"] = []string{""}
	}
	return h
}

func fileHeader(name string, changed time.Time) http.Header {
	h := http.Header{}
	if kind := fileKinds[strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))]; kind != "" {
		h.Set("Content-Type", kind)
	}
	if !changed.IsZero() {
		h.Set("Last-Modified", changed.UTC().Format(http.TimeFormat))
	}
	return h
}

func sniffed(b []byte) string {
	kind, _, _ := strings.Cut(http.DetectContentType(b), ";")
	return kind
}

// fileKinds are the types of files by how their names end, as in net/base/mime_util.cc.
var fileKinds = map[string]string{
	"ai":    "application/postscript",
	"apk":   "application/vnd.android.package-archive",
	"apng":  "image/apng",
	"avif":  "image/avif",
	"bin":   "application/octet-stream",
	"bmp":   "image/bmp",
	"cer":   "application/x-x509-ca-cert",
	"com":   "application/octet-stream",
	"crt":   "application/x-x509-ca-cert",
	"crx":   "application/x-chrome-extension",
	"css":   "text/css",
	"csv":   "text/csv",
	"doc":   "application/msword",
	"docx":  "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"dot":   "application/msword",
	"ehtml": "text/html",
	"eml":   "message/rfc822",
	"eps":   "application/postscript",
	"epub":  "application/epub+zip",
	"exe":   "application/octet-stream",
	"flac":  "audio/flac",
	"gif":   "image/gif",
	"gz":    "application/gzip",
	"htm":   "text/html",
	"html":  "text/html",
	"ico":   "image/x-icon",
	"ics":   "text/calendar",
	"jfif":  "image/jpeg",
	"jpe":   "image/jpeg",
	"jpeg":  "image/jpeg",
	"jpg":   "image/jpeg",
	"js":    "text/javascript",
	"json":  "application/json",
	"jxl":   "image/jxl",
	"m3u8":  "application/x-mpegurl",
	"m4a":   "audio/x-m4a",
	"m4v":   "video/mp4",
	"md":    "text/markdown",
	"mht":   "multipart/related",
	"mhtml": "multipart/related",
	"mjs":   "text/javascript",
	"mka":   "audio/matroska",
	"mkv":   "video/matroska",
	"mp3":   "audio/mpeg",
	"mp4":   "video/mp4",
	"mpe":   "video/mpeg",
	"mpeg":  "video/mpeg",
	"mpg":   "video/mpeg",
	"oga":   "audio/ogg",
	"ogg":   "audio/ogg",
	"ogm":   "video/ogg",
	"ogv":   "video/ogg",
	"opus":  "audio/ogg",
	"p7c":   "application/pkcs7-mime",
	"p7m":   "application/pkcs7-mime",
	"p7s":   "application/pkcs7-signature",
	"p7z":   "application/pkcs7-mime",
	"pdf":   "application/pdf",
	"pjp":   "image/jpeg",
	"pjpeg": "image/jpeg",
	"png":   "image/png",
	"ppt":   "application/vnd.ms-powerpoint",
	"pptx":  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"ps":    "application/postscript",
	"rdf":   "application/rdf+xml",
	"rss":   "application/rss+xml",
	"rtf":   "application/rtf",
	"sh":    "text/x-sh",
	"shtm":  "text/html",
	"shtml": "text/html",
	"svg":   "image/svg+xml",
	"svgz":  "image/svg+xml",
	"swf":   "application/x-shockwave-flash",
	"swl":   "application/x-shockwave-flash",
	"tar":   "application/x-tar",
	"text":  "text/plain",
	"tgz":   "application/gzip",
	"tif":   "image/tiff",
	"tiff":  "image/tiff",
	"txt":   "text/plain",
	"vtt":   "text/vtt",
	"wasm":  "application/wasm",
	"wav":   "audio/wav",
	"weba":  "audio/webm",
	"webm":  "video/webm",
	"webp":  "image/webp",
	"woff":  "application/font-woff",
	"xbl":   "text/xml",
	"xbm":   "image/x-xbitmap",
	"xht":   "application/xhtml+xml",
	"xhtm":  "application/xhtml+xml",
	"xhtml": "application/xhtml+xml",
	"xls":   "application/vnd.ms-excel",
	"xlsx":  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"xml":   "text/xml",
	"xsl":   "text/xml",
	"xslt":  "text/xml",
	"xul":   "application/vnd.mozilla.xul+xml",
	"zip":   "application/zip",
}

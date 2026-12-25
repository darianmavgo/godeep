package content

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"godeep/pkg/web/css"
	"godeep/pkg/web/dom"
)

// FileAsk is what a file field wants to be chosen.
type FileAsk struct {
	Several bool
	About   string   // what the files are, "" for any
	Ends    []string // of their names, without the dot; nil for any
}

// ChosenFile is a file that the person has chosen for a page.
type ChosenFile struct {
	Name     string // without its folder
	Modified int64  // in ms since 1970
	Data     []byte
	Path     string // for the browser itself, not for pages; "": it isn't known
}

// ChooseFilesFunc has the person choose files. It waits for them, or for the
// end of ctx; none are chosen if they change their mind.
type ChooseFilesFunc func(ctx context.Context, ask FileAsk) ([]ChosenFile, error)

// chooseFiles opens the dialog of the file field n.
func (p *Page) chooseFiles(n *dom.Node) {
	if p.filePicker == nil || p.choosing || css.Disabled(n) || n.HasAttr("webkitdirectory") { // no folders yet
		return
	}
	if !p.active() {
		p.AddConsole("warning", "File chooser dialog can only be shown with a user activation.")
		return
	}
	p.usedAt.Store(0)
	if p.EnsureJS() != nil || p.JSDOM == nil {
		return
	}
	ask := askFor(n.Get("accept"))
	ask.Several = n.HasAttr("multiple")
	rt, id, choose := p.Runtime, p.JSDOM.ID(n), p.filePicker
	p.choosing = true
	p.spawn(func(ctx context.Context) {
		files, err := choose(ctx, ask)
		if !ask.Several && len(files) > 1 {
			files = files[:1]
		}
		if ctx.Err() != nil {
			return
		}
		rt.Post(func() {
			p.choosing = false
			if err != nil {
				p.AddConsole("error", err.Error())
				return
			}
			args := []any{id}
			for _, f := range files {
				args = append(args, f.Name, kindOfFile(f.Name), f.Modified, rt.V8().NewArrayBuffer(f.Data))
			}
			_, _ = rt.Call("__filesChosen", args...)
			p.Changed()
		})
	})
}

// chosenFiles is what the file field n holds.
func (p *Page) chosenFiles(name string, n *dom.Node) (out []formEntry) {
	if p.Runtime != nil && p.JSDOM != nil {
		id := p.JSDOM.ID(n)
		v, _ := p.Runtime.Call("__fieldFiles", id)
		list, _ := v.([]any)
		for i, f := range list {
			f, _ := f.([]any)
			if len(f) < 3 {
				continue
			}
			value, _ := f[0].(string)
			kind, _ := f[1].(string)
			if kind == "" {
				kind = "application/octet-stream"
			}
			buf := p.Runtime.V8().NewArrayBuffer(make([]byte, toIntAny(f[2])))
			_, _ = p.Runtime.Call("__fieldFile", id, i, buf)
			out = append(out, formEntry{name: name, value: value, file: &formFile{kind: kind, data: bufferBytes(buf)}})
		}
	}
	if out == nil {
		out = []formEntry{{name: name, file: &formFile{kind: "application/octet-stream"}}}
	}
	return out
}

// askFor is what the accept attribute of a field asks for, in the words of
// Chromium's FileSelectHelper::GetFileTypesFromAcceptType.
func askFor(accept string) (ask FileAsk) {
	valid := 0
	for _, a := range strings.Split(accept, ",") {
		a = strings.ToLower(strings.TrimSpace(a))
		had := len(ask.Ends)
		if end, ok := strings.CutPrefix(a, "."); ok {
			if end != "" && !strings.ContainsAny(end, `*?;\/:"<>|`) && !strings.ContainsFunc(end, func(r rune) bool { return r < ' ' }) {
				ask.Ends = append(ask.Ends, end)
			}
		} else if family, _, ok := strings.Cut(a, "/"); ok {
			switch a {
			case "image/*":
				ask.About = "Image Files"
			case "audio/*":
				ask.About = "Audio Files"
			case "video/*":
				ask.About = "Video Files"
			}
			for _, k := range fileKinds {
				if a == k.kind || a == family+"/*" && strings.HasPrefix(k.kind, family+"/") {
					ask.Ends = append(ask.Ends, strings.Split(k.ends, ",")...)
				}
			}
		}
		if len(ask.Ends) > had {
			valid++
		}
	}
	slices.Sort(ask.Ends)
	if ask.Ends = slices.Compact(ask.Ends); valid > 1 || ask.About == "" && valid > 0 {
		ask.About = "Custom Files"
	}
	if valid == 0 {
		ask.About = ""
	}
	return ask
}

// kindOfFile is the type of a chosen file, "" for one that isn't well known.
func kindOfFile(name string) string {
	end := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if end == "" {
		return ""
	}
	for _, k := range fileKinds {
		if slices.Contains(strings.Split(k.ends, ","), end) {
			return k.kind
		}
	}
	return ""
}

// fileKinds is from Chromium's net/base/mime_util.cc; the first that fits counts.
var fileKinds = []struct{ kind, ends string }{
	{"video/webm", "webm"},
	{"audio/mpeg", "mp3"},
	{"application/wasm", "wasm"},
	{"application/x-chrome-extension", "crx"},
	{"application/xhtml+xml", "xhtml,xht,xhtm"},
	{"audio/flac", "flac"},
	{"audio/matroska", "mka"},
	{"audio/mp3", "mp3"},
	{"audio/ogg", "ogg,oga,opus"},
	{"audio/wav", "wav"},
	{"audio/webm", "webm"},
	{"audio/x-m4a", "m4a"},
	{"image/avif", "avif"},
	{"image/gif", "gif"},
	{"image/jpeg", "jpeg,jpg,jpe"},
	{"image/jxl", "jxl"},
	{"image/png", "png"},
	{"image/apng", "png,apng"},
	{"image/svg+xml", "svg,svgz"},
	{"image/webp", "webp"},
	{"multipart/related", "mht,mhtml"},
	{"text/css", "css"},
	{"text/html", "html,htm,shtml,shtm"},
	{"text/javascript", "js,mjs"},
	{"text/xml", "xml"},
	{"video/matroska", "mkv"},
	{"video/mp4", "mp4,m4v"},
	{"video/ogg", "ogv,ogm"},
	{"text/csv", "csv"},
	{"image/x-icon", "ico"},
	{"application/epub+zip", "epub"},
	{"application/font-woff", "woff"},
	{"application/gzip", "gz,tgz"},
	{"application/javascript", "js"},
	{"application/json", "json"},
	{"application/msword", "doc,dot"},
	{"application/octet-stream", "bin,exe,com"},
	{"application/pdf", "pdf"},
	{"application/pkcs7-mime", "p7m,p7c,p7z"},
	{"application/pkcs7-signature", "p7s"},
	{"application/postscript", "ps,eps,ai"},
	{"application/rdf+xml", "rdf"},
	{"application/rss+xml", "rss"},
	{"application/rtf", "rtf"},
	{"application/vnd.android.package-archive", "apk"},
	{"application/vnd.mozilla.xul+xml", "xul"},
	{"application/vnd.ms-excel", "xls"},
	{"application/vnd.ms-powerpoint", "ppt"},
	{"application/vnd.openxmlformats-officedocument.presentationml.presentation", "pptx"},
	{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "xlsx"},
	{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "docx"},
	{"application/x-gzip", "gz,tgz"},
	{"application/x-mpegurl", "m3u8"},
	{"application/x-shockwave-flash", "swf,swl"},
	{"application/x-tar", "tar"},
	{"application/x-x509-ca-cert", "cer,crt"},
	{"application/xml", "xml"},
	{"application/zip", "zip"},
	{"audio/webm", "weba"},
	{"image/bmp", "bmp"},
	{"image/jpeg", "jfif,pjpeg,pjp"},
	{"image/tiff", "tiff,tif"},
	{"image/vnd.microsoft.icon", "ico"},
	{"image/x-png", "png"},
	{"image/x-xbitmap", "xbm"},
	{"message/rfc822", "eml"},
	{"text/calendar", "ics"},
	{"text/html", "ehtml"},
	{"text/markdown", "md"},
	{"text/plain", "txt,text"},
	{"text/vtt", "vtt"},
	{"text/x-sh", "sh"},
	{"text/xml", "xsl,xbl,xslt"},
	{"video/mpeg", "mpeg,mpg,mpe"},
}

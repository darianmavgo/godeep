package sh

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"gioui.org/widget/material"

	"godeep/apps/gofar"
	"godeep/apps/gofar/gofargio"
	"godeep/kernel/dev"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
)

func init() {
	builtins["gofar"] = builtin{
		"gofar [URL|PATH|BANQUET]: GoFar, the browser: in a desktop terminal it opens a window (a Banquet bar, a navigator, pages 4 layers deep with images, SQLite files as grids: sample.db/table/-col[0:100]); else full screen (j/k scroll, q/Esc quit)",
		browseCmd,
	}
	builtins["browse"] = builtin{
		"browse URL|PATH: open with GoFar (a window in the desktop)",
		browseCmd,
	}
	builtins["open"] = builtin{
		"open PATH|URL: open a local file or URL with GoFar (a window in the desktop)",
		browseCmd,
	}
}

// gofarHome is what a GoFar window opens without a target.
const gofarHome = "darianhickman.com"

type docLine struct {
	text    string
	heading bool
	link    bool
}

// gofarIO is how GoFar reads files (the shell's volumes) and the network.
func gofarIO(env Env) (readLocal func(ctx context.Context, path string) ([]byte, error), fetch func(context.Context, string) ([]byte, error)) {
	readLocal = func(ctx context.Context, path string) ([]byte, error) {
		f, rel, err := openPath(ctx, env, path)
		if err != nil {
			return nil, err
		}
		return fs.ReadFile(f, rel)
	}
	fetch = func(ctx context.Context, u string) ([]byte, error) {
		return fetchURL(ctx, env, u)
	}
	return readLocal, fetch
}

// gofarTarget makes a domain typed alone ("example.com/about") a https
// URL, unless it is a local file or a Banquet URL into one.
func gofarTarget(target string, exists func(string) bool) string {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "/") || strings.Contains(target, ":") || !strings.Contains(target, ".") {
		return target
	}
	if exists(target) {
		return target
	}
	if b, ok := gofar.ParseBanquet(target); ok && exists(b.Dataset) {
		return target
	}
	return "https://" + target
}

func browseCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) > 1 || len(args) == 0 && env.OpenGio == nil {
		return errors.New("usage: gofar|open|browse URL | PATH | BANQUET")
	}
	target := gofarHome
	if len(args) == 1 {
		target = args[0]
	}
	// In a desktop terminal (not a pipe), GoFar is a window.
	if env.OpenGio != nil && env.In == nil && env.Out == nil {
		return openGoFarWindow(ctx, env, target, env.OpenGio)
	}
	read, fetch := gofarIO(env)
	readLocal := func(path string) ([]byte, error) { return read(ctx, path) }
	target = gofarTarget(target, func(p string) bool { _, err := readLocal(p); return err == nil })

	doc, err := gofar.Open(ctx, target, readLocal, fetch)
	if err != nil {
		return err
	}

	disp, _, err := findDisplay(env)
	if err != nil {
		return gofar.RenderText(env.out(), doc)
	}

	var keys <-chan byte
	if env.TTY != nil {
		rawKeys, release, err := env.TTY.Raw()
		if err == nil {
			defer release()
			keys = rawKeys
		}
	}

	// Fan in pointer/wheel events from input devices so links and scrolling work with the mouse.
	var inputs chan input.Event
	if env.Dev != nil {
		inputs = make(chan input.Event, 64)
		ictx, icancel := context.WithCancel(ctx)
		defer icancel()
		for _, s := range env.Dev.List() {
			if s.State != dev.Ready {
				continue
			}
			for _, src := range input.All(s.Service) {
				ch := src.Subscribe(ictx)
				proc.Kthread("gofar-input", func() {
					for ev := range ch {
						select {
						case inputs <- ev:
						default:
						}
					}
				})
			}
		}
	}

	navigate := func(nctx context.Context, nextTarget string) (*gofar.Document, error) {
		return gofar.Open(nctx, nextTarget, readLocal, fetch)
	}

	return gofar.RenderDisplayInteractive(ctx, disp, keys, inputs, doc, navigate)
}

// openGoFarWindow opens GoFar on target in a Gio window of the desktop
// (open is Env.OpenGio). The window's loads run on kernel threads; each
// reads through the window's own context, so closing it stops them.
func openGoFarWindow(_ context.Context, env Env, target string, open func(context.Context, string, func(*material.Theme, func()) GioApp) error) error {
	read, fetch := gofarIO(env)
	return open(context.Background(), "GoFar", func(th *material.Theme, close func()) GioApp {
		return gofargio.New(th, gofargio.Options{
			Open: func(ctx context.Context, t string) (*gofar.Document, error) {
				readLocal := func(p string) ([]byte, error) { return read(ctx, p) }
				t = gofarTarget(t, func(p string) bool { _, err := readLocal(p); return err == nil })
				return gofar.OpenPage(ctx, t, readLocal, fetch)
			},
			Images: func(ctx context.Context, doc *gofar.Document, put func(string, image.Image)) {
				gofar.LoadImages(ctx, doc, func(p string) ([]byte, error) { return read(ctx, p) }, fetch, put)
			},
			Go:    proc.Kthread,
			Close: close,
		}, target)
	})
}

func fetchURL(ctx context.Context, env Env, u string) ([]byte, error) {
	n, err := network(ctx, env)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
			return n.Dial(dctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{Time: wallNow(env)},
	}
	c := &http.Client{Timeout: 20 * time.Second, Transport: tr}
	// Through godeep.db's cache table when GODEEPDATA is there.
	if st, err := godeepDB(ctx, env); err == nil {
		return gofar.CachedFetch(st, c, "godeep-browse/0.1", 2<<20)(ctx, u)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "godeep-browse/0.1")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

// parseHTMLDoc extracts a title and readable wrapped lines from HTML (or plain text).
func parseHTMLDoc(src string) (title string, lines []docLine) {
	var (
		inTag    bool
		tagBuf   strings.Builder
		textBuf  strings.Builder
		inTitle  bool
		skipBody int // inside <script> or <style>
		heading  bool
		inLink   bool
	)

	flush := func() {
		s := strings.TrimSpace(html.UnescapeString(textBuf.String()))
		textBuf.Reset()
		if s == "" {
			return
		}
		// Collapse internal whitespace.
		fields := strings.Fields(s)
		joined := strings.Join(fields, " ")
		if inTitle {
			title = joined
			return
		}
		lines = append(lines, docLine{text: joined, heading: heading, link: inLink})
	}

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if ch == '<' {
			if skipBody == 0 {
				// Keep inline text until block boundary.
			}
			inTag = true
			tagBuf.Reset()
			continue
		}
		if inTag {
			if ch == '>' {
				inTag = false
				tag := strings.ToLower(strings.TrimSpace(tagBuf.String()))
				if sp := strings.IndexAny(tag, " \t\r\n"); sp >= 0 {
					tag = tag[:sp]
				}
				switch tag {
				case "script", "style":
					skipBody++
				case "/script", "/style":
					if skipBody > 0 {
						skipBody--
					}
				case "title":
					flush()
					inTitle = true
				case "/title":
					flush()
					inTitle = false
				case "h1", "h2", "h3":
					flush()
					heading = true
				case "/h1", "/h2", "/h3":
					flush()
					heading = false
					lines = append(lines, docLine{})
				case "p", "/p", "div", "/div", "br", "br/", "tr", "/tr", "pre", "/pre":
					flush()
				case "li":
					flush()
					textBuf.WriteString("• ")
				case "/li":
					flush()
				case "a":
					inLink = true
				case "/a":
					inLink = false
				}
			} else {
				tagBuf.WriteByte(ch)
			}
			continue
		}
		if skipBody == 0 {
			textBuf.WriteByte(ch)
		}
	}
	flush()
	return title, lines
}

func renderDoc(ctx context.Context, disp gpu.Display, keys <-chan byte, title string, lines []docLine) error {
	size := disp.Size()
	surf, err := disp.NewSurface(ctx, size.X, size.Y)
	if err != nil {
		return err
	}
	if err := disp.Show(ctx, surf); err != nil {
		return err
	}

	f, err := font.UI(15)
	if err != nil {
		return err
	}

	bg := color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	fg := color.RGBA{0xc0, 0xca, 0xf5, 0xff}
	accent := color.RGBA{0x7a, 0xa2, 0xf7, 0xff}
	linkCol := color.RGBA{0x7d, 0xcf, 0xff, 0xff}

	lineH := f.Height + 6
	visible := max(1, (size.Y-40)/lineH)
	top := 0

	draw := func() {
		gpu.Fill(surf, surf.Bounds(), bg)
		drawMediaHeader(surf, fmt.Sprintf("%s  (j/k scroll, q/Esc quit)", title))
		y := 36
		for i := top; i < len(lines) && i < top+visible; i++ {
			col := fg
			st := font.Regular
			if lines[i].heading {
				col = accent
				st = font.Bold
			} else if lines[i].link {
				col = linkCol
			}
			f.String(surf.Pix(), surf.Stride(), surf.Bounds(), 16, y, lines[i].text, st, col)
			y += lineH
		}
		_ = surf.Present(ctx, surf.Bounds())
	}

	draw()
	if keys == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case b, ok := <-keys:
			if !ok {
				return nil
			}
			switch b {
			case 'q', 'Q', 0x1b, 0x03:
				return nil
			case 'j', ' ':
				if top+visible < len(lines) {
					top++
					draw()
				}
			case 'k':
				if top > 0 {
					top--
					draw()
				}
			}
		}
	}
}

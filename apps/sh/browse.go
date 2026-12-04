package sh

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"image/color"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"godeep/apps/gofar"
	"godeep/kernel/dev"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
)

func init() {
	builtins["gofar"] = builtin{
		"gofar URL|PATH: GoFar graphical browser & file viewer (j/k scroll, q/Esc quit)",
		browseCmd,
	}
	builtins["browse"] = builtin{
		"browse URL|PATH: open with GoFar (j/k scroll, q/Esc quit)",
		browseCmd,
	}
	builtins["open"] = builtin{
		"open PATH|URL: open a local file or URL with GoFar",
		browseCmd,
	}
}

type docLine struct {
	text    string
	heading bool
	link    bool
}

func browseCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: gofar|open|browse URL | PATH")
	}
	target := args[0]

	readLocal := func(path string) ([]byte, error) {
		f, rel, err := openPath(ctx, env, path)
		if err != nil {
			return nil, err
		}
		return fs.ReadFile(f, rel)
	}
	fetch := func(fctx context.Context, u string) ([]byte, error) {
		return fetchURL(fctx, env, u)
	}

	// If target has no scheme and isn't a local file, treat domain-like inputs as https://.
	if !strings.Contains(target, "://") && !strings.HasPrefix(target, "/") && !strings.Contains(target, ":") {
		if _, err := readLocal(target); err != nil && strings.Contains(target, ".") {
			target = "https://" + target
		}
	}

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

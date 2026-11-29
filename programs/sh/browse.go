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

	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/proc"
)

func init() {
	builtins["browse"] = builtin{
		"browse URL|PATH: pure-Go lightweight HTML/document browser (j/k scroll, q/Esc quit)",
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
		return errors.New("usage: browse http[s]://URL | PATH")
	}
	target := args[0]

	var raw []byte
	var err error
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		raw, err = fetchURL(ctx, env, target)
	} else {
		f, rel, oerr := openPath(ctx, env, target)
		if oerr != nil {
			return oerr
		}
		raw, err = fs.ReadFile(f, rel)
	}
	if err != nil {
		return err
	}

	title, lines := parseHTMLDoc(string(raw))
	if title == "" {
		title = target
	}

	disp, _, err := findDisplay(env)
	if err != nil {
		// Headless fallback: print parsed document to stdout.
		fmt.Fprintf(env.out(), "=== %s ===\n", title)
		for _, l := range lines {
			fmt.Fprintln(env.out(), l.text)
		}
		return nil
	}

	var keys <-chan byte
	if env.TTY != nil {
		rawKeys, release, err := env.TTY.Raw()
		if err == nil {
			defer release()
			keys = rawKeys
		}
	}

	return renderDoc(ctx, disp, keys, title, lines)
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

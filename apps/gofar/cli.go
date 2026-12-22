package gofar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
)

// CLIUsage documents the shared GoFar command-line interface (used identically
// by the godeep shell builtin `gofar` and the host CLI `godeep gofar`).
const CLIUsage = `usage: gofar [OPTIONS] [URL|PATH|BANQUET ...]
  -t, --text             render page as plain text to stdout
  -r, --raw              print raw response/file bytes without HTML rendering
  -l, --links            list extracted links on the page
  -i, --include          print HTTP status and response headers before output
  -v, --verbose          dump HTTP request/response exchange (imroc/req) to stderr
  -X, --request METHOD   HTTP request method (GET, POST, PUT, DELETE, HEAD, ...)
  -H, --header 'K: V'    request header (repeatable)
  -d, --data DATA        request body (implies POST unless -X is set)
  -A, --user-agent UA    override User-Agent
  -o, --output PATH      write output to PATH
  -m, --timeout SEC      request timeout in seconds (default 20)
  -k, --insecure         skip TLS certificate verification
  --impersonate PROFILE  TLS/HTTP2 profile: chrome (default), firefox, safari, none
  --http3                enable HTTP/3 (QUIC)
  --no-cache             bypass godeep.db's HTTP cache
  --render-png PATH      render the first target to a 1280x960 PNG file
  --gui                  open GUI window (desktop / standalone web UI)
  --addr ADDR            listen address for standalone --gui (default 127.0.0.1:8088)
  --no-open              do not auto-launch browser window in standalone --gui`

// CLIOptions holds parsed GoFar command-line flags and positional targets.
type CLIOptions struct {
	Targets     []string
	Text        bool
	Raw         bool
	Links       bool
	Include     bool
	Verbose     bool
	Method      string
	Headers     [][2]string
	Body        string
	UserAgent   string
	Output      string
	Timeout     time.Duration
	Insecure    bool
	Impersonate string
	HTTP3       bool
	NoCache     bool
	RenderPNG   string
	GUI         bool
	GUISet      bool
	Addr        string
	NoOpen      bool
	Help        bool
}

// WantsCLI reports whether flags explicitly ask for command-line execution
// instead of opening an interactive GUI window.
func (o *CLIOptions) WantsCLI() bool {
	return o.Text || o.Raw || o.Links || o.Include || o.Verbose ||
		o.Method != "" || len(o.Headers) > 0 || o.Body != "" ||
		o.Output != "" || o.RenderPNG != "" || o.Help
}

// RequestOptions converts CLIOptions into RequestOptions for imroc/req.
func (o *CLIOptions) RequestOptions(dumpTo io.Writer) RequestOptions {
	ro := RequestOptions{
		Method:      o.Method,
		Headers:     o.Headers,
		Body:        o.Body,
		UserAgent:   o.UserAgent,
		Impersonate: o.Impersonate,
		Timeout:     o.Timeout,
		Insecure:    o.Insecure,
		HTTP3:       o.HTTP3,
		NoCache:     o.NoCache,
	}
	if o.Verbose && dumpTo != nil {
		ro.DumpTo = dumpTo
	}
	return ro
}

// NormalizeTarget turns a bare domain ("example.com/about") into an https URL,
// unless it already has a scheme, starts with "/", has a volume prefix (":"),
// has no dot, or exists as a local file or Banquet SQLite path.
func NormalizeTarget(target string, exists func(string) bool) string {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "/") || strings.Contains(target, ":") || !strings.Contains(target, ".") {
		return target
	}
	if exists != nil {
		if exists(target) {
			return target
		}
		if b, ok := ParseBanquet(target); ok && exists(b.Dataset) {
			return target
		}
	}
	return "https://" + target
}

// ParseCLIArgs parses GoFar command-line arguments in POSIX/GNU style (flags
// may appear before or after positional targets, and both -flag and --flag
// forms are accepted).
func ParseCLIArgs(args []string) (*CLIOptions, error) {
	o := &CLIOptions{
		Impersonate: "chrome",
		Addr:        "127.0.0.1:8088",
	}
	nextVal := func(i *int, flagName string, inline string, hasInline bool) (string, error) {
		if hasInline {
			return inline, nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("gofar: option %s requires an argument", flagName)
		}
		*i++
		return args[*i], nil
	}
	parseHeader := func(s string) error {
		k, v, ok := strings.Cut(s, ":")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return fmt.Errorf("gofar: bad header %q (want 'Name: Value')", s)
		}
		o.Headers = append(o.Headers, [2]string{k, strings.TrimSpace(v)})
		return nil
	}

	stopFlags := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if stopFlags || a == "-" || !strings.HasPrefix(a, "-") {
			o.Targets = append(o.Targets, a)
			continue
		}
		if a == "--" {
			stopFlags = true
			continue
		}
		name, inline, hasInline := strings.Cut(a, "=")
		switch name {
		case "-h", "--help", "-help":
			o.Help = true
		case "-t", "--text", "-text":
			o.Text = true
		case "-r", "--raw", "-raw":
			o.Raw = true
		case "-l", "--links", "-links":
			o.Links = true
		case "-i", "--include", "-include":
			o.Include = true
		case "-v", "--verbose", "-verbose", "--dump", "-dump":
			o.Verbose = true
		case "-k", "--insecure", "-insecure":
			o.Insecure = true
		case "--http3", "-http3":
			o.HTTP3 = true
		case "--no-cache", "-no-cache":
			o.NoCache = true
		case "--no-open", "-no-open":
			o.NoOpen = true
		case "--gui", "-gui":
			o.GUISet = true
			if hasInline {
				b, err := strconv.ParseBool(inline)
				if err != nil {
					return nil, fmt.Errorf("gofar: bad --gui value %q", inline)
				}
				o.GUI = b
			} else {
				o.GUI = true
			}
		case "-X", "--request", "-request":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			o.Method = strings.ToUpper(strings.TrimSpace(v))
		case "-H", "--header", "-header":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			if err := parseHeader(v); err != nil {
				return nil, err
			}
		case "-d", "--data", "-data":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			o.Body = v
		case "-A", "--user-agent", "-user-agent":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			o.UserAgent = v
		case "-o", "--output", "-output":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			o.Output = v
		case "-m", "--timeout", "-timeout":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			sec, err := strconv.ParseFloat(v, 64)
			if err != nil || sec <= 0 {
				return nil, fmt.Errorf("gofar: bad timeout %q", v)
			}
			o.Timeout = time.Duration(sec * float64(time.Second))
		case "--impersonate", "-impersonate":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			v = strings.ToLower(strings.TrimSpace(v))
			switch v {
			case "chrome", "firefox", "safari", "none", "off":
				o.Impersonate = v
			default:
				return nil, fmt.Errorf("gofar: unknown --impersonate profile %q (want chrome, firefox, safari, or none)", v)
			}
		case "--render-png", "-render-png":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			o.RenderPNG = v
		case "--addr", "-addr":
			v, err := nextVal(&i, name, inline, hasInline)
			if err != nil {
				return nil, err
			}
			o.Addr = v
		default:
			return nil, fmt.Errorf("gofar: unknown option %s", name)
		}
	}
	return o, nil
}

// CLIEnv provides the I/O, filesystem, network client, and optional HTTP cache
// for RunCLI. Both `apps/sh/browse.go` and `cmd/gofar/main.go` populate it.
type CLIEnv struct {
	Out       io.Writer
	Err       io.Writer
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, data []byte) error
	Store     *settings.Store
	Client    *http.Client
	ReqOpts   RequestOptions
}

// RunCLI executes GoFar in command-line mode for opts.Targets using imroc/req.
func RunCLI(ctx context.Context, opts *CLIOptions, env CLIEnv) error {
	out := env.Out
	if out == nil {
		out = io.Discard
	}
	errOut := env.Err
	if errOut == nil {
		errOut = out
	}
	if opts.Help {
		_, err := fmt.Fprintln(out, CLIUsage)
		return err
	}
	if len(opts.Targets) == 0 {
		return errors.New(CLIUsage)
	}

	ro := env.ReqOpts
	if ro.Method == "" {
		ro.Method = opts.Method
	}
	if len(ro.Headers) == 0 {
		ro.Headers = opts.Headers
	}
	if ro.Body == "" {
		ro.Body = opts.Body
	}
	if ro.UserAgent == "" {
		ro.UserAgent = opts.UserAgent
	}
	if ro.Impersonate == "" {
		ro.Impersonate = opts.Impersonate
	}
	if ro.Timeout == 0 {
		ro.Timeout = opts.Timeout
	}
	ro.Insecure = ro.Insecure || opts.Insecure
	ro.HTTP3 = ro.HTTP3 || opts.HTTP3
	ro.NoCache = ro.NoCache || opts.NoCache
	if opts.Verbose && ro.DumpTo == nil {
		ro.DumpTo = errOut
	}

	client := env.Client
	if client == nil {
		client = NewReqClient(ro)
	}

	exists := func(p string) bool {
		if env.ReadFile == nil {
			return false
		}
		_, err := env.ReadFile(p)
		return err == nil
	}

	fetchCached := CachedReqFetch(env.Store, client, ro)

	// --render-png renders the first target to PNG.
	if opts.RenderPNG != "" {
		if env.WriteFile == nil {
			return errors.New("gofar: --render-png: filesystem write unavailable")
		}
		target := NormalizeTarget(opts.Targets[0], exists)
		doc, err := Open(ctx, target, env.ReadFile, fetchCached)
		if err != nil {
			return err
		}
		img, err := RenderToRGBA(doc, 1280, 960, 0)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return err
		}
		if err := env.WriteFile(opts.RenderPNG, buf.Bytes()); err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "rendered %s -> %s\n", target, opts.RenderPNG)
		return err
	}

	var outBuf bytes.Buffer
	dst := out
	if opts.Output != "" {
		dst = &outBuf
	}

	directHTTP := opts.Include || opts.Raw || ro.method() != http.MethodGet || ro.Body != ""
	for i, rawTarget := range opts.Targets {
		if i > 0 {
			fmt.Fprintln(dst)
		}
		target := NormalizeTarget(rawTarget, exists)
		isHTTP := strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")

		if isHTTP && directHTTP {
			resp, body, err := ReqDo(ctx, client, ro, target)
			if err != nil {
				return fmt.Errorf("gofar: %s: %w", target, err)
			}
			if opts.Include {
				writeHTTPHeaders(dst, resp)
			}
			if ro.method() == http.MethodHead {
				if !opts.Include {
					writeHTTPHeaders(dst, resp)
				}
				continue
			}
			if opts.Raw {
				if _, err := dst.Write(body); err != nil {
					return err
				}
				if resp.StatusCode >= 400 {
					return fmt.Errorf("gofar: %s: %s", target, resp.Status)
				}
				continue
			}
			doc, err := DetectAndParse(target, body)
			if err != nil {
				return fmt.Errorf("gofar: %s: %w", target, err)
			}
			if opts.Links {
				renderLinks(dst, doc)
			} else if err := RenderText(dst, doc); err != nil {
				return err
			}
			if resp.StatusCode >= 400 {
				return fmt.Errorf("gofar: %s: %s", target, resp.Status)
			}
			continue
		}

		if opts.Raw && !isHTTP {
			if env.ReadFile == nil {
				return errors.New("gofar: local filesystem unavailable")
			}
			b, err := env.ReadFile(strings.TrimPrefix(target, "file://"))
			if err != nil {
				return fmt.Errorf("gofar: %s: %w", target, err)
			}
			if _, err := dst.Write(b); err != nil {
				return err
			}
			continue
		}

		doc, err := OpenPage(ctx, target, env.ReadFile, fetchCached)
		if err != nil {
			return fmt.Errorf("gofar: %s: %w", target, err)
		}
		if opts.Links {
			renderLinks(dst, doc)
			continue
		}
		if err := RenderText(dst, doc); err != nil {
			return err
		}
	}

	if opts.Output != "" {
		if env.WriteFile == nil {
			return errors.New("gofar: -o: filesystem write unavailable")
		}
		if err := env.WriteFile(opts.Output, outBuf.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

func writeHTTPHeaders(w io.Writer, resp *http.Response) {
	if resp == nil {
		return
	}
	fmt.Fprintf(w, "%s %s\n", resp.Proto, resp.Status)
	keys := make([]string, 0, len(resp.Header))
	for k := range resp.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range resp.Header[k] {
			fmt.Fprintf(w, "%s: %s\n", k, v)
		}
	}
	fmt.Fprintln(w)
}

func renderLinks(w io.Writer, doc *Document) {
	seen := map[string]bool{}
	n := 0
	for _, line := range doc.Lines {
		if line.Href == "" {
			continue
		}
		resolved := ResolveHref(doc.Target, line.Href)
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		n++
		label := strings.TrimSpace(line.Text)
		if label != "" && label != resolved {
			fmt.Fprintf(w, "[%d] %s -> %s\n", n, label, resolved)
		} else {
			fmt.Fprintf(w, "[%d] %s\n", n, resolved)
		}
	}
	if n == 0 {
		fmt.Fprintln(w, "(no links)")
	}
}

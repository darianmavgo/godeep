package sh

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/youtube"
)

func init() {
	builtins["youtube"] = builtin{
		"youtube [--url] [--search] [--quality N] [--sample] <URL|ID|QUERY>: play a YouTube video on the hardware AVD player",
		youtubeCmd,
	}
	builtins["yt"] = builtin{
		"yt [--url] [--search] [--quality N] [--sample] <URL|ID|QUERY>: alias for youtube",
		youtubeCmd,
	}
}

const youtubeUsage = `usage: youtube [OPTIONS] <URL | VIDEO_ID | SEARCH QUERY>
  --url          resolve and print title + direct MP4 stream URL(s) without downloading
  --search       list top search results without playing
  --quality N    max vertical resolution in pixels (default 1080, e.g. 720, 480, 360)
  --sample       download and play a public-domain CC-BY H.264+AAC MP4 sample`

type youtubeOpts struct {
	urlOnly    bool
	searchOnly bool
	sample     bool
	maxHeight  int
	target     string
}

func parseYouTubeArgs(args []string) (*youtubeOpts, error) {
	o := &youtubeOpts{maxHeight: 1080}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-h", "--help":
			return nil, errors.New(youtubeUsage)
		case "--url", "-u":
			o.urlOnly = true
		case "--search", "-s":
			o.searchOnly = true
		case "--sample":
			o.sample = true
		case "--quality", "-q":
			if i+1 >= len(args) {
				return nil, errors.New("youtube: --quality requires a number (e.g. 720 or 1080)")
			}
			i++
			q, err := strconv.Atoi(strings.TrimSuffix(strings.ToLower(args[i]), "p"))
			if err != nil || q <= 0 {
				return nil, fmt.Errorf("youtube: bad quality %q", args[i])
			}
			o.maxHeight = q
		default:
			if strings.HasPrefix(a, "-") && len(rest) == 0 {
				return nil, fmt.Errorf("youtube: unknown option %s", a)
			}
			rest = append(rest, a)
		}
	}
	o.target = strings.TrimSpace(strings.Join(rest, " "))
	if !o.sample && o.target == "" {
		return nil, errors.New(youtubeUsage)
	}
	return o, nil
}

func youtubeHTTPClient(ctx context.Context, env Env) (*http.Client, func(), error) {
	n, err := network(ctx, env)
	if err != nil {
		return nil, nil, err
	}
	tr := &http.Transport{
		DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
			return n.Dial(dctx, "tcp", addr)
		},
		TLSClientConfig: &tls.Config{Time: wallNow(env)},
	}
	return &http.Client{Transport: tr}, tr.CloseIdleConnections, nil
}

func youtubeCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	o, err := parseYouTubeArgs(args)
	if err != nil {
		return err
	}

	hc, cleanup, err := youtubeHTTPClient(ctx, env)
	if err != nil {
		return fmt.Errorf("youtube: network: %w", err)
	}
	defer cleanup()

	yt := youtube.NewClient(hc)

	if o.sample {
		return youtubePlaySample(ctx, env, p, yt, o.urlOnly)
	}

	if o.searchOnly {
		results, err := yt.Search(ctx, o.target, 5)
		if err != nil {
			return err
		}
		for i, r := range results {
			fmt.Fprintf(env.out(), "%d. [%s] %s (%s, %s)\n", i+1, r.ID, r.Title, r.Author, r.Duration)
		}
		return nil
	}

	videoID, ok := youtube.ParseVideoID(o.target)
	if !ok {
		fmt.Fprintf(env.out(), "youtube: searching %q...\n", o.target)
		results, err := yt.Search(ctx, o.target, 1)
		if err != nil {
			return err
		}
		videoID = results[0].ID
		fmt.Fprintf(env.out(), "youtube: matched [%s] %s\n", results[0].ID, results[0].Title)
	}

	resolve := func(h int) (*youtube.Video, error) { return yt.Resolve(ctx, videoID, h) }
	limit := int64(youtubeMaxBytes)
	if o.urlOnly {
		limit = math.MaxInt64 // nothing is downloaded
	}
	v, err := resolveYouTubeToFit(o.maxHeight, limit, resolve)
	if err != nil {
		return err
	}

	pv := v.PrimaryVideo()
	fmt.Fprintf(env.out(), "title:  %s\n", v.Title)
	if v.Author != "" {
		fmt.Fprintf(env.out(), "author: %s\n", v.Author)
	}
	if pv != nil {
		fmt.Fprintf(env.out(), "stream: %dx%d @%dfps (%s) via %s\n", pv.Width, pv.Height, pv.FPS, pv.MimeType, v.ClientName)
	}
	if v.Audio != nil {
		fmt.Fprintf(env.out(), "audio:  %s (%s)\n", v.Audio.MimeType, formatBytes(v.Audio.ContentLength))
	}
	if total := v.TotalBytes(); total > 0 {
		fmt.Fprintf(env.out(), "size:   %s\n", formatBytes(total))
	}

	if o.urlOnly {
		if v.Muxed != nil {
			fmt.Fprintf(env.out(), "url:    %s\n", v.Muxed.URL)
		}
		if v.Video != nil {
			fmt.Fprintf(env.out(), "video:  %s\n", v.Video.URL)
		}
		if v.Audio != nil {
			fmt.Fprintf(env.out(), "audio:  %s\n", v.Audio.URL)
		}
		return nil
	}

	dstPath := "ram:/youtube-" + v.ID + ".mp4"
	if err := downloadYouTubeToVFS(ctx, env, yt, v, dstPath, env.out()); err != nil {
		return err
	}

	fmt.Fprintf(env.out(), "playing %s (%s)\n", v.Title, dstPath)
	session.bind(p, env)
	writePlayer(env, session.load([]string{dstPath}))
	if env.TTY != nil && env.Out == nil {
		return playerKeys(ctx, env)
	}
	return nil
}

func youtubePlaySample(ctx context.Context, env Env, p *proc.Proc, yt *youtube.Client, urlOnly bool) error {
	fmt.Fprintf(env.out(), "title:  %s\n", youtube.SampleMP4Title)
	if urlOnly {
		fmt.Fprintf(env.out(), "url:    %s\n", youtube.SampleMP4URL)
		return nil
	}
	dstPath := "ram:/youtube-sample.mp4"
	w, rel, err := writable(ctx, env, dstPath)
	if err != nil {
		return fmt.Errorf("youtube: %w", err)
	}
	f, err := w.Create(rel)
	if err != nil {
		return fmt.Errorf("youtube: create %s: %w", dstPath, err)
	}
	s := &youtube.Stream{URL: youtube.SampleMP4URL}
	lastPrint := time.Time{}
	_, dlErr := yt.DownloadStream(ctx, s, "godeep/youtube", f, func(done, total int64) {
		if time.Since(lastPrint) >= time.Second || (total > 0 && done >= total) {
			lastPrint = time.Now()
			if total > 0 {
				fmt.Fprintf(env.out(), "downloading sample: %s / %s (%d%%)\n", formatBytes(done), formatBytes(total), done*100/total)
			} else {
				fmt.Fprintf(env.out(), "downloading sample: %s\n", formatBytes(done))
			}
		}
	})
	closeErr := f.Close()
	if dlErr != nil {
		return dlErr
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Fprintf(env.out(), "playing %s (%s)\n", youtube.SampleMP4Title, dstPath)
	session.bind(p, env)
	writePlayer(env, session.load([]string{dstPath}))
	if env.TTY != nil && env.Out == nil {
		return playerKeys(ctx, env)
	}
	return nil
}

// youtubeMaxBytes caps one download. The whole video is held in memory while
// it is muxed, again as a file on the RAM disk, and again when the player opens
// it, and the Mac gives the Go heap 4 GB: a 506 MiB video ran it out and reset
// the machine.
const youtubeMaxBytes = 320 << 20

// youtubeHeights are the qualities tried, best first, until one fits.
var youtubeHeights = []int{1080, 720, 480, 360, 240, 144}

// resolveYouTubeToFit resolves the best quality up to maxHeight whose download
// is at most limit bytes.
func resolveYouTubeToFit(maxHeight int, limit int64, resolve func(height int) (*youtube.Video, error)) (*youtube.Video, error) {
	v, err := resolve(maxHeight)
	if err != nil {
		return nil, err
	}
	for _, h := range youtubeHeights {
		if v.TotalBytes() <= limit {
			return v, nil
		}
		if h >= maxHeight {
			continue
		}
		if v, err = resolve(h); err != nil {
			return nil, err
		}
	}
	if n := v.TotalBytes(); n > limit {
		return nil, fmt.Errorf("youtube: %q is too long to play: %s at the lowest quality, and the limit is %s", v.Title, formatBytes(n), formatBytes(limit))
	}
	return v, nil
}

// removeOldYouTube frees the RAM disk of earlier downloads. A player that has
// one open keeps its own copy.
func removeOldYouTube(w vfs.Writable) {
	old, err := fs.Glob(w, "youtube-*.mp4")
	if err != nil {
		return
	}
	for _, name := range old {
		_ = w.Remove(name)
	}
}

func downloadYouTubeToVFS(ctx context.Context, env Env, yt *youtube.Client, v *youtube.Video, dstPath string, out io.Writer) error {
	w, rel, err := writable(ctx, env, dstPath)
	if err != nil {
		return fmt.Errorf("youtube: %w", err)
	}
	if strings.HasPrefix(dstPath, "ram:") {
		removeOldYouTube(w)
	}
	f, err := w.Create(rel)
	if err != nil {
		return fmt.Errorf("youtube: create %s: %w", dstPath, err)
	}
	if g, ok := f.(interface{ Grow(int64) error }); ok {
		if n := v.TotalBytes(); n > 0 {
			if err := g.Grow(n); err != nil {
				f.Close()
				return fmt.Errorf("youtube: %w", err)
			}
		}
	}
	var lastStage string
	var lastPrint time.Time
	dlErr := yt.DownloadMP4(ctx, v, f, func(stage string, done, total int64) {
		if out == nil {
			return
		}
		now := time.Now()
		if stage != lastStage || now.Sub(lastPrint) >= time.Second || (total > 0 && done >= total) {
			lastStage = stage
			lastPrint = now
			switch {
			case stage == "mux":
				fmt.Fprintf(out, "muxing H.264 + AAC -> %s...\n", dstPath)
			case total > 0:
				fmt.Fprintf(out, "downloading %s: %s / %s (%d%%)\n", stage, formatBytes(done), formatBytes(total), done*100/total)
			default:
				fmt.Fprintf(out, "downloading %s: %s\n", stage, formatBytes(done))
			}
		}
	})
	closeErr := f.Close()
	if dlErr != nil {
		return dlErr
	}
	return closeErr
}

// launchYouTubeFromGoFar resolves and downloads a YouTube video clicked in
// GoFar on a background kernel thread, then opens it straight in the desktop's
// hardware AVD video player.
func launchYouTubeFromGoFar(env Env, rawURL string) {
	videoID, ok := youtube.ParseVideoID(rawURL)
	if !ok {
		return
	}
	proc.Kthread("youtube-gofar", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		hc, cleanup, err := youtubeHTTPClient(ctx, env)
		if err != nil {
			return
		}
		defer cleanup()
		yt := youtube.NewClient(hc)
		fail := func(err error) {
			_ = notify(ctx, env, "YouTube", "Can't play this video", err.Error(), "")
		}
		v, err := resolveYouTubeToFit(1080, youtubeMaxBytes, func(h int) (*youtube.Video, error) { return yt.Resolve(ctx, videoID, h) })
		if err != nil {
			fail(err)
			return
		}
		dstPath := "ram:/youtube-" + v.ID + ".mp4"
		if err := downloadYouTubeToVFS(ctx, env, yt, v, dstPath, nil); err != nil {
			fail(err)
			return
		}
		session.load([]string{dstPath})
	})
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

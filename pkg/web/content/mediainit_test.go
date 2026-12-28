package content

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/webm"
)

// The initialization segments that ffmpeg's encoders made, and whether Chrome
// takes each for a SourceBuffer of each type, also with other profiles and
// levels than the segment's.
//
//go:embed testdata/init
var initFiles embed.FS

func TestInitializationSegments(t *testing.T) {
	list, err := initFiles.ReadFile("testdata/init/chrome.txt")
	if err != nil {
		t.Fatal(err)
	}
	taken, refused := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		data, err := initFiles.ReadFile("testdata/init/" + f[0])
		if err != nil {
			t.Fatal(err)
		}
		tracks := initTracks(t, f[0], data)
		b := &mediaBuffer{mime: f[1], codecs: codecsOf(f[1]), group: &frameGroup{}}
		err = b.fits(tracks)
		if strings.Contains(f[1], "mp4a.67") {
			continue // Chrome tells kinds of AAC apart here, and we don't need to
		}
		if (err == nil) != (f[2] == "taken") {
			t.Errorf("%s as %s: %v, and Chrome has it %s", f[0], f[1], err, f[2])
		}
		if err == nil {
			taken++
			continue
		}
		refused++
		if s := b.explain(err).Error(); !strings.Contains(s, "append refused: ") || !strings.Contains(s, strings.ReplaceAll(f[1], `"`, `\"`)) || !strings.Contains(s, "segment has ") {
			t.Errorf("%s as %s: %s", f[0], f[1], s)
		} else if refused == 1 {
			t.Log(s)
		}
	}
	if taken < 40 || refused < 40 {
		t.Fatalf("only %d taken and %d refused", taken, refused)
	}
}

func initTracks(t *testing.T, name string, data []byte) []*mp4.Track {
	if strings.HasSuffix(name, ".mp4") {
		f, err := mp4.Open(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(name, err)
		}
		return f.Tracks
	}
	d := webm.NewDemuxer(nil, 0)
	d.Strict = true
	d.Feed(data)
	for at := int64(0); at < int64(len(data)); {
		next, _, err := d.Step(at)
		if err == io.EOF || err == webm.ErrShort {
			break
		}
		if err != nil {
			t.Fatal(name, err)
		}
		at = next
	}
	return d.Tracks()
}

// A refused append is one line in the log. Chromium's console has none for it.
func TestRefusedAppendIsLogged(t *testing.T) {
	data, err := initFiles.ReadFile("testdata/init/opus.webm")
	if err != nil {
		t.Fatal(err)
	}
	list := strings.Trim(strings.ReplaceAll(fmt.Sprint(data), " ", ","), "[]")
	var mu sync.Mutex
	var logged []string
	p, err := LoadHTMLWithOptions(t.Context(), "http://127.0.0.1/", `<video></video><script>
		const v = document.querySelector("video"), ms = new MediaSource();
		v.src = URL.createObjectURL(ms);
		ms.onsourceopen = () => ms.addSourceBuffer('video/webm; codecs="vp8"').appendBuffer(new Uint8Array([`+list+`]));
	</script>`, Options{Fetcher: withAAC(), MediaLog: func(s string) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, s)
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = `append refused: the segment has opus, and the type names vp08 (the type is "video/webm; codecs=\"vp8\"", the initialization segment has audio "Opus" 48000 Hz)`
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if done, _ := p.EvalV8(t.Context(), `String(!!v.error)`); done == "true" {
			break
		}
	}
	console := 0
	for _, c := range p.Console {
		if strings.Contains(c.Text, want) {
			console++
		}
	}
	mu.Lock()
	defer mu.Unlock()
	inLog := 0
	for _, s := range logged {
		if s == "video: "+want {
			inLog++
		}
	}
	if console != 0 || inLog != 1 {
		t.Fatalf("%d lines in the console and %d in the log; console %v, log %q", console, inLog, p.Console, logged)
	}
}

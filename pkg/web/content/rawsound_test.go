package content

import (
	"bytes"
	"slices"
	"strings"
	"os"
	"testing"
	"time"

	"godeep/pkg/mp4"
)

// beepAAC is beepAudio's AAC as an .aac file has it: an ADTS header before
// each frame.
var beepAAC = func() (out []byte) {
	f, err := mp4.Open(bytes.NewReader(beepAudio), int64(len(beepAudio)))
	if err != nil {
		panic(err)
	}
	for _, t := range f.Tracks {
		if t.Codec != "mp4a" {
			continue
		}
		kind, rate, channels := t.Config[0]>>3, t.Config[0]&7<<1|t.Config[1]>>7, t.Config[1]>>3&15
		for _, s := range t.Samples {
			n := s.Size + 7
			out = append(out, 0xff, 0xf1, (kind-1)<<6|rate<<2|channels>>2, channels<<6|byte(n>>11), byte(n>>3), byte(n<<5)|0x1f, 0xfc)
			out = append(out, beepAudio[s.Offset:s.Offset+int64(s.Size)]...)
		}
	}
	return out
}()

func rawBuffer(kind string) (*mediaPlayer, *mediaBuffer) {
	pl := testPlayer(nil, nil)
	pl.duration = -1
	b := &mediaBuffer{pl: pl, audio: true}
	b.raw, b.group = kind, &frameGroup{sequence: true}
	pl.bufs = []*mediaBuffer{b}
	return pl, b
}

// However a stream is cut, and whatever tags are in it, its frames are there
// one after another.
func TestAppendRaw(t *testing.T) {
	tag := append([]byte("ID3\x04\x00\x00\x00\x00\x07\x68"), make([]byte, 1000)...)
	last := append([]byte("TAG"), bytes.Repeat([]byte(" "), 125)...)
	icy := []byte("ICY 200 OK\r\nicy-name: test\r\n\r\n")
	for kind, file := range map[string][]byte{"mp3": beepMP3, "aac": beepAAC} {
		_, frames, err := openFrames(file)
		if err != nil {
			t.Fatal(err)
		}
		for name, b := range map[string][]byte{"alone": file, "tags": slices.Concat(tag, file, last), "station": slices.Concat(icy, file), "dirt": slices.Concat([]byte("dirt"), file)} {
			for _, step := range []int{len(b), 1500, 97} {
				pl, buf := rawBuffer(kind)
				for at := 0; at < len(b); at += step {
					if err := buf.append(b[at:min(at+step, len(b))]); err != nil {
						t.Fatalf("%s, %s by %d: %v", kind, name, step, err)
					}
				}
				if len(buf.samples) != len(frames) || pl.duration != forever || len(buf.pending) > 0 || buf.parsing() {
					t.Fatalf("%s, %s by %d: %d frames of %d, %v long, %d bytes left", kind, name, step, len(buf.samples), len(frames), pl.duration, len(buf.pending))
				}
				for i, s := range buf.samples {
					if !bytes.Equal(s.data, frames[i].data) || (s.decode-frames[i].decode).Abs() > time.Millisecond {
						t.Fatalf("%s, %s by %d: frame %d at %v, want %v", kind, name, step, i, s.decode, frames[i].decode)
					}
				}
				if r := buf.buffered(); len(r) != 2 || r[0] != 0 || (r[1]-frames[len(frames)-1].end).Abs() > time.Millisecond {
					t.Errorf("%s, %s by %d: buffered %v", kind, name, step, r)
				}
			}
		}

		// The page can move what comes next, though not within a frame.
		_, b := rawBuffer(kind)
		if err := b.append(tag[:100]); err != nil || !b.setOffset(time.Second) {
			t.Errorf("%s: within a tag: %v", kind, err)
		}
		if err := b.append(append(tag[100:len(tag):len(tag)], file...)); err != nil {
			t.Fatal(err)
		}
		if r := b.buffered(); len(r) != 2 || r[0] != time.Second {
			t.Errorf("%s: moved: %v", kind, r)
		}
		if err := b.append(file[skipID3(file):][:500]); err != nil || b.setOffset(0) || b.setMode(true) {
			t.Errorf("%s: an offset was set within a frame, %v", kind, err)
		}
		_, b = rawBuffer(kind)
		if err := b.append([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}); err == nil {
			t.Errorf("%s: what isn't a frame was taken", kind)
		}
	}
}

// A page can feed a sound file without a container to the player.
func TestMediaSourceRaw(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<audio id=a></audio><script>
		globalThis.log = [MediaSource.isTypeSupported("audio/mpeg"), MediaSource.isTypeSupported("audio/aac"), MediaSource.isTypeSupported('audio/aac; codecs="mp4a.40.2"')];
		const ms = new MediaSource();
		a.src = URL.createObjectURL(ms);
		ms.onsourceopen = () => {
			const b = ms.addSourceBuffer("audio/mpeg");
			log.push(b.mode);
			try { b.mode = "segments"; } catch (e) { log.push(e.name); }
			b.changeType("audio/mp4"); b.mode = "segments"; log.push(b.mode);
			b.changeType("audio/aac"); log.push(b.mode, "done");
		};</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := ""
	for end := time.Now().Add(8 * time.Second); !strings.Contains(s, "done") && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		if s, err = p.EvalV8(t.Context(), "log.join()"); err != nil {
			t.Fatal(err)
		}
	}
	if s != "true,true,false,sequence,TypeError,segments,sequence,done" {
		t.Error(s, p.Console)
	}
}

func FuzzAppendRaw(f *testing.F) {
	f.Add(true, beepMP3[:3000], 700)
	f.Add(false, beepAAC[:3000], 700)
	f.Fuzz(func(t *testing.T, mp3 bool, b []byte, cut int) {
		kind := "aac"
		if mp3 {
			kind = "mp3"
		}
		_, buf := rawBuffer(kind)
		cut = min(max(cut, 0), len(b))
		_ = buf.append(b[:cut])
		_ = buf.append(b[cut:])
		_, _, _ = openFrames(b)
	})
}

// HE-AAC's header names half the rate that the sound has.
func TestHEAAC(t *testing.T) {
	b, err := os.ReadFile("../../aac/testdata/stereo.aac")
	if err != nil {
		t.Fatal(err)
	}
	track, frames, err := openFrames(b)
	if err != nil || track.Rate != 24000 || len(frames) != 16 {
		t.Fatal(track, len(frames), err)
	}
	pl := testPlayer(nil, frames)
	pl.volume, pl.running = 1, true
	pl.base, pl.since = 200*time.Millisecond, time.Now()
	s := &soundStream{pl: pl}
	s.fill()
	if s.frameRate != 48000 || len(s.left) != 2048 || s.step != 48000./soundRate {
		t.Errorf("%g Hz, %d samples, step %g", s.frameRate, len(s.left), s.step)
	}
	for range 6 { // the first are silent
		s.fill()
	}
	same := true
	for i, v := range s.left {
		same = same && v == s.right[i]
	}
	if same {
		t.Error("both channels are the same")
	}
	var p Page
	for _, c := range []string{"mp4a.40.5", "mp4a.40.05", "mp4a.40.29"} {
		if a := p.mediaType(`audio/mp4; codecs="` + c + `"`); a != "probably" {
			t.Errorf("%s: %q", c, a)
		}
	}
}

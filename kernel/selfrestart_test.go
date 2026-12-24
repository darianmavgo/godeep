package kernel

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/kernel/input"
	"godeep/kernel/klog"
	"godeep/kernel/vfs"
	"godeep/pkg/goboot/netslot"
	"godeep/pkg/settings"
)

func TestRestartDecision(t *testing.T) {
	bad := startFacts{why: "the panel's firmware crashed", age: 2 * time.Second, back: wayInstalled}
	for name, c := range map[string]struct {
		change         func(*startFacts)
		restart, clear bool
		say            string
	}{
		"the crash":           {func(f *startFacts) {}, true, false, ""},
		"a build tried once":  {func(f *startFacts) { f.back = wayTry }, true, false, ""},
		"a good start":        {func(f *startFacts) { f.why = "" }, false, false, ""},
		"good after a bad":    {func(f *startFacts) { f.why, f.noted = "", true }, false, true, ""},
		"another failure":     {func(f *startFacts) { f.why, f.err = "", errors.New("no DCP") }, false, false, ""},
		"other after a bad":   {func(f *startFacts) { f.why, f.err, f.noted = "", errors.New("no DCP"), true }, false, false, ""},
		"the second bad one":  {func(f *startFacts) { f.noted = true }, false, false, "second try"},
		"turned off":          {func(f *startFacts) { f.off = selfRestartOff }, false, false, selfRestartOff},
		"notes can't be read": {func(f *startFacts) { f.noteErr = errors.New("damaged") }, false, false, "damaged"},
		"disk read-only":      {func(f *startFacts) { f.readonly = true }, false, false, "written"},
		"someone typed":       {func(f *startFacts) { f.used = "someone pressed a key" }, false, false, "pressed a key"},
		"too late":            {func(f *startFacts) { f.age = time.Minute }, false, false, "1m0s ago"},
		"another build next":  {func(f *startFacts) { f.back = wayNone }, false, false, "another build"},
	} {
		f := bad
		c.change(&f)
		if restart, clear, say := f.decide(); restart != c.restart || clear != c.clear || !strings.Contains(say, c.say) || (say == "") != (c.say == "") {
			t.Errorf("%s: restart %v, clear %v, %q", name, restart, clear, say)
		}
	}
}

// packed is a gzipped Image: a header, the code, then data with the commit.
func packed(code []byte, commit string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write(make([]byte, 4096))
	z.Write(code)
	z.Write(bytes.Repeat([]byte("data"), 700<<10))
	z.Write([]byte(commit))
	z.Write(make([]byte, 1000))
	z.Close()
	return b.Bytes()
}

func randomCode(seed uint64) []byte {
	rnd, b := rand.New(rand.NewPCG(seed, 1)), make([]byte, 3<<20+77)
	for i := range b {
		b[i] = byte(rnd.Uint32())
	}
	return b
}

func TestSameBuild(t *testing.T) {
	code := randomCode(1)
	other := bytes.Clone(code)
	other[len(other)-1]++
	image := packed(code, "93a205cd")
	for name, c := range map[string]struct {
		image  []byte
		code   []byte
		at     int64
		commit string
		want   bool
	}{
		"the same":        {image, code, 4096, "93a205cd", true},
		"other code":      {image, other, 4096, "93a205cd", false},
		"another place":   {image, code, 4095, "93a205cd", false},
		"another commit":  {image, code, 4096, "c91e87a0", false},
		"cut short":       {image[:len(image)-9], code, 4096, "93a205cd", false},
		"not packed":      {code, code, 0, "93a205cd", false},
		"no code to know": {image, nil, 0, "93a205cd", false},
		"no commit":       {image, code, 4096, "", false},
	} {
		if got := sameBuild(bytes.NewReader(c.image), c.code, c.at, c.commit); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Starts one after the other, with the volumes as directories.
func TestRestartOnce(t *testing.T) {
	was := Commit
	Commit = "93a205cd"
	defer func() { Commit = was }()
	ctx := t.Context()
	code := randomCode(2)
	const why = "the panel's firmware crashed"
	data, first := hostVolume(t), hostVolume(t)
	space := vfs.New(ctx, nil)
	space.Mount("GODEEPDATA", data)
	space.Mount(netslot.Label1, first)
	put := func(v vfs.Writable, name string, b []byte) {
		t.Helper()
		v.Mkdir("godeep")
		v.Mkdir("godeep/try")
		if err := v.WriteFile(name, b); err != nil {
			t.Fatal(err)
		}
	}
	start := func(fault string, during func(*selfRestarter)) (restarts int, said string) {
		t.Helper()
		log := klog.New(nil, 0)
		r := &selfRestarter{fs: space, label: "GODEEPDATA", log: log, boot: time.Now(), restart: func(context.Context) { restarts++ }}
		r.SelfRestart = SelfRestart{Code: code, CodeAt: 4096, Fault: func(context.Context, func(context.Context, string) (any, error)) (string, error) {
			if during != nil {
				during(r)
			}
			return fault, nil
		}}
		if err := r.run(ctx); err != nil {
			t.Fatal(err)
		}
		return restarts, string(log.Bytes())
	}
	noted := func() bool {
		_, ok, err := settings.ForPackage[selfRestartNote](settings.Open(data), "godeep/kernel").Get(ctx, selfRestartKey)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	asked := func() bool {
		_, err := fs.Stat(data, netslot.TryOnceRel)
		return err == nil
	}

	put(first, netslot.ActiveRel, []byte("1\n"))
	put(first, netslot.ImageRel, packed(randomCode(3), "00000000"))
	if n, said := start(why, nil); n != 0 || noted() || !strings.Contains(said, "another build") {
		t.Fatalf("to another build: %d, %s", n, said)
	}
	// Tried once: it is asked for again.
	put(data, netslot.TryImageRel, packed(code, Commit))
	n, said := start(why, nil)
	if n != 1 || !noted() || !asked() || !strings.Contains(said, "by itself") || !strings.Contains(said, why) {
		t.Fatalf("a try: %d, asked for again %v, %s", n, asked(), said)
	}
	// GoBoot takes the request away. The second bad start stays.
	if err := data.Remove(netslot.TryOnceRel); err != nil {
		t.Fatal(err)
	}
	if n, said := start(why, nil); n != 0 || !noted() || asked() || !strings.Contains(said, "godeep's own, not a crash") {
		t.Fatalf("the second: %d, %s", n, said)
	}
	// A good one clears the note, so that the next bad one is helped.
	if n, said := start("", nil); n != 0 || noted() || !strings.Contains(said, "godeep's own, not a crash") {
		t.Fatalf("a good one: %d, %s", n, said)
	}
	put(first, netslot.ImageRel, packed(code, Commit))
	if n, said := start(why, nil); n != 1 || !noted() || asked() {
		t.Fatalf("installed: %d, asked for again %v, %s", n, asked(), said)
	}
	start("", nil)
	// Someone typed while the display was tried.
	if n, said := start(why, func(r *selfRestarter) { r.HandleInput(input.Event{Kind: input.KeyDown}) }); n != 0 || noted() || !strings.Contains(said, "pressed a key") {
		t.Fatalf("typed: %d, %s", n, said)
	}
	// Another build is to be tried at the next restart.
	put(data, netslot.TryOnceRel, netslot.FormatTryOnce(netslot.TryOnce{}))
	if n, said := start(why, nil); n != 0 || noted() || !asked() {
		t.Fatalf("a pending try: %d, %s", n, said)
	}
}

func hostVolume(t *testing.T) vfs.Writable {
	t.Helper()
	v, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return v
}

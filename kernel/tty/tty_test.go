package tty

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func feed(s string, closeAfter bool) <-chan byte {
	c := make(chan byte, len(s))
	for i := 0; i < len(s); i++ {
		c <- s[i]
	}
	if closeAfter {
		close(c)
	}
	return c
}

func TestReadLine(t *testing.T) {
	var out bytes.Buffer
	tt := New(feed("ab\x7fc\x1b[Ad\r\nnext\n\x03\x04", true), &out, true)
	ctx := context.Background()
	if l, err := tt.ReadLine(ctx); l != "acd" || err != nil {
		t.Fatalf("got %q %v", l, err)
	}
	if l, err := tt.ReadLine(ctx); l != "next" || err != nil {
		t.Fatalf("got %q %v", l, err)
	}
	if _, err := tt.ReadLine(ctx); !errors.Is(err, ErrInterrupt) {
		t.Fatalf("want interrupt, got %v", err)
	}
	if _, err := tt.ReadLine(ctx); err != io.EOF {
		t.Fatalf("want EOF on ^D, got %v", err)
	}
	if _, err := tt.ReadLine(ctx); err != io.EOF || !tt.Closed() {
		t.Fatalf("want EOF+closed, got %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("\b \b")) {
		t.Fatalf("no backspace echo: %q", out.String())
	}
}

// screen replays echoed output onto one line (\b moves left), the way a
// terminal shows it.
func screen(out string) string {
	var line []byte
	pos := 0
	for i := 0; i < len(out); i++ {
		switch c := out[i]; c {
		case '\b':
			if pos > 0 {
				pos--
			}
		case '\n':
			line, pos = nil, 0
		default:
			if pos < len(line) {
				line[pos] = c
			} else {
				line = append(line, c)
			}
			pos++
		}
	}
	return strings.TrimRight(string(line), " ")
}

func TestTypeaheadDoesNotBlock(t *testing.T) {
	in := make(chan byte)
	var out bytes.Buffer
	tt := New(in, &out, false)
	defer tt.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 40; i++ {
			in <- 'x'
			in <- '\n'
		}
		in <- 3 // ^C must still be read after the queue filled
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("line discipline blocked on a full typeahead queue")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	saw := false
	for {
		_, err := tt.ReadLine(ctx)
		if errors.Is(err, ErrInterrupt) {
			saw = true
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !saw {
		t.Fatal("^C was dropped")
	}
}

func TestLineEditing(t *testing.T) {
	cases := []struct{ keys, want string }{
		{"helo\x1b[Dl\r", "hello"},           // left, insert
		{"world\x01hello \r", "hello world"}, // ^A, insert at the start
		{"abc\x1b[D\x1b[D\x1b[3~\r", "ac"},   // delete under the cursor
		{"abc\x1b[H\x1b[C\x7f\r", "bc"},      // home, right, backspace
		{"one two\x17three\r", "one three"},  // ^W
		{"junk\x15ok\r", "ok"},               // ^U
		{"hello\x01\x0b\r", ""},              // ^A ^K: delete to the end
		{"hello\x1b[3;5~\r", ""},             // Cmd+Backspace: delete to the start
		{"hello\x1b[1;3D\r", "hello"},        // Option+Left stays on the word
		{"one two\x1b[1;3DX\r", "one Xtwo"},  // Option+Left, insert
		{"ab\x1bOD\x1bOCc\r", "abc"},         // ESC O cursor keys
	}
	for _, c := range cases {
		var out bytes.Buffer
		tt := New(feed(c.keys, false), &out, true)
		l, err := tt.ReadLine(context.Background())
		tt.Close()
		if err != nil || l != c.want {
			t.Errorf("%q: got %q %v, want %q", c.keys, l, err, c.want)
		}
	}
	// What the terminal shows matches the line.
	var out bytes.Buffer
	tt := New(feed("wrld\x1b[D\x1b[D\x1b[Do\x1b[F!", false), &out, true)
	defer tt.Close()
	time.Sleep(50 * time.Millisecond)
	tt.mu.Lock() // the discipline writes under it
	shown := out.String()
	tt.mu.Unlock()
	if got := screen(shown); got != "world!" {
		t.Fatalf("screen shows %q", got)
	}
}

func TestHistory(t *testing.T) {
	var out bytes.Buffer
	keys := "first\rsecond\r\x1b[A\x1b[A\r" + // up twice: first
		"\x1b[A\x1b[A\x1b[B\r" + // history is first, second, first: up, up, down = first
		"typing\x1b[A\x1b[B more\r" // browsing keeps the line being typed
	tt := New(feed(keys, false), &out, true)
	defer tt.Close()
	ctx := context.Background()
	for _, want := range []string{"first", "second", "first", "first", "typing more"} {
		if l, err := tt.ReadLine(ctx); err != nil || l != want {
			t.Fatalf("got %q %v, want %q", l, err, want)
		}
	}
}

func TestRaw(t *testing.T) {
	in := make(chan byte, 16)
	out := &bytes.Buffer{}
	var mu sync.Mutex
	w := writerFunc(func(b []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return out.Write(b) })
	tt := New(in, w, true)
	defer tt.Close()
	raw, release, err := tt.Raw()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := tt.Raw(); err != ErrBusy {
		t.Fatalf("second Raw: %v", err)
	}
	for _, b := range []byte("a\x1b[A\x03\r") {
		in <- b
	}
	var got []byte
	for len(got) < 6 {
		got = append(got, <-raw)
	}
	if string(got) != "a\x1b[A\x03\r" {
		t.Fatalf("raw got %q", got)
	}
	mu.Lock()
	echoed := out.String()
	mu.Unlock()
	if echoed != "" {
		t.Fatalf("raw input echoed: %q", echoed)
	}
	release()
	release()
	for _, b := range []byte("ls\r") {
		in <- b
	}
	line, err := tt.ReadLine(context.Background())
	if err != nil || line != "ls" {
		t.Fatalf("after release: %q %v", line, err)
	}
	if c, r := tt.Size(); c != 0 || r != 0 {
		t.Fatal("size known")
	}
	tt.SetSize(100, 40)
	if c, r := tt.Size(); c != 100 || r != 40 {
		t.Fatalf("size %d %d", c, r)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

type fakeCompleter []string

func (f fakeCompleter) Complete(_ context.Context, before string) (int, []string) {
	start := strings.LastIndexByte(before, ' ') + 1
	var out []string
	for _, c := range f {
		if strings.HasPrefix(c, before[start:]) {
			out = append(out, c)
		}
	}
	return start, out
}
func (fakeCompleter) Prompt() string { return "$ " }

func TestComplete(t *testing.T) {
	var out syncBuf
	in := make(chan byte, 64)
	tt := New(in, &out, true)
	tt.SetCompleter(fakeCompleter{"lsdev", "ls", "lsblk", "dmesg", "dir/"})
	ctx := context.Background()
	send := func(s string) {
		for i := 0; i < len(s); i++ {
			in <- s[i]
		}
	}
	send("dm\t-f\r") // one candidate: filled in, with a space
	if l, _ := tt.ReadLine(ctx); l != "dmesg -f" {
		t.Fatalf("got %q", l)
	}
	send("cat d\tx\r") // two: dir/ and dmesg share only "d"; listed
	if l, _ := tt.ReadLine(ctx); l != "cat dx" {
		t.Fatalf("got %q", l)
	}
	if !strings.Contains(out.String(), "cat d\ndmesg  dir/\n$ cat d") {
		t.Fatalf("no list: %q", out.String())
	}
	send("lsb\t\r")
	if l, _ := tt.ReadLine(ctx); l != "lsblk " {
		t.Fatalf("got %q", l)
	}
	send("x di\tf\r") // a directory: no space after
	if l, _ := tt.ReadLine(ctx); l != "x dir/f" {
		t.Fatalf("got %q", l)
	}
	tt.SetCompleter(nil)
	send("ls\t\r")
	if l, _ := tt.ReadLine(ctx); l != "ls" {
		t.Fatalf("got %q", l)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestCtrlL(t *testing.T) {
	var out syncBuf
	tt := New(feed("ab\x0cc\r", false), &out, true)
	tt.SetCompleter(fakeCompleter{})
	if l, _ := tt.ReadLine(context.Background()); l != "abc" {
		t.Fatalf("got %q", l)
	}
	if !strings.Contains(out.String(), "\x1b[H\x1b[2J$ ab") {
		t.Fatalf("no clear and redraw: %q", out.String())
	}
}

// UTF-8 characters are typed, edited and deleted whole.
func TestUnicodeLine(t *testing.T) {
	var out syncBuf
	// é ✓ 漢 😀, then backspace (removes 😀), left, delete-word-less edit:
	// left over 漢, insert "x", end
	in := "é✓漢😀\x7f\x1b[Dx\r"
	tt := New(feed(in, false), &out, true)
	l, err := tt.ReadLine(context.Background())
	if err != nil || l != "é✓x漢" {
		t.Fatalf("got %q %v", l, err)
	}
	// the cursor moved back one column per character, not per byte
	if !strings.Contains(out.String(), "x漢\b") || strings.Contains(out.String(), "x漢\b\b\b") {
		t.Fatalf("echo %q", out.String())
	}
}

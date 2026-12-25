package wire

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/qpack"
	"github.com/quic-go/quic-go/http3/table"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestTableOfStandard: the examples of RFC 9204, appendix B, for a decoder.
func TestTableOfStandard(t *testing.T) {
	d := table.NewDecoder(220, 1)
	headers := func(stream int64, block string, want ...string) {
		t.Helper()
		got, err := d.Decode(stream, unhex(t, block), 1000, nil)
		var have []string
		for _, f := range got {
			have = append(have, f.Name+"="+f.Value)
		}
		if err != nil || !slices.Equal(have, want) {
			t.Errorf("%s: %v %v, want %v", block, have, err, want)
		}
	}
	told := func(said string) {
		t.Helper()
		if rest, err := d.Instruct(unhex(t, said)); err != nil || len(rest) > 0 {
			t.Errorf("%s: %x left, %v", said, rest, err)
		}
	}
	answers := func(want string) {
		t.Helper()
		if got := d.Answers(); !bytes.Equal(got, unhex(t, want)) {
			t.Errorf("answered %x, want %s", got, want)
		}
	}
	headers(0, "0000 510b 2f69 6e64 6578 2e68 746d 6c", ":path=/index.html")
	answers("")
	told("3fbd01 c00f 7777 772e 6578 616d 706c 652e 636f 6d c10c 2f73 616d 706c 652f 7061 7468")
	headers(4, "0381 10 11", ":authority=www.example.com", ":path=/sample/path")
	answers("84")
	told("4a63 7573 746f 6d2d 6b65 790c 6375 7374 6f6d 2d76 616c 7565")
	told("02")
	headers(8, "0500 80 c1 81", ":authority=www.example.com", ":path=/", "custom-key=custom-value")
	d.Cancel(8)
	answers("88 48")
	told("810d 6375 7374 6f6d 2d76 616c 7565 32")
	headers(12, "0000 c1", ":path=/")
	answers("01")

	for what, said := range map[string]string{"room": "3fff03", "no entry": "80 01 61", "no static": "ff40 0161", "copy": "1e"} {
		d := table.NewDecoder(220, 1)
		if _, err := d.Instruct(unhex(t, said)); err == nil {
			t.Errorf("%s: taken", what)
		}
	}
	for what, block := range map[string]string{"empty": "", "one byte": "00", "no entry": "0000 80", "before the first": "0081 10", "too new": "0100 80", "too many": "ff10 00 80", "no static": "0000 ff40", "cut": "0000 510b 2f"} {
		if f, err := table.NewDecoder(220, 1).Decode(0, unhex(t, block), 1000, nil); err == nil {
			t.Errorf("%s: %v", what, f)
		}
	}
}

// TestTableBothSides: whatever is said when, headers come out as they went in,
// and no more streams wait than may.
func TestTableBothSides(t *testing.T) {
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 9))
		room, own, blocked := uint64(r.IntN(2000)), uint64(r.IntN(2000)), uint64(r.IntN(4))
		e, d := table.NewEncoder(own), table.NewDecoder(room, blocked)
		type sent struct {
			stream int64
			block  []byte
			want   []table.Field
		}
		var blocks []sent
		var said, answered []byte
		waiting := make(chan string, 1000)
		waits := 0
		read := func(s sent) {
			waits++
			go func() {
				got, err := d.Decode(s.stream, s.block, 1<<20, nil)
				if err != nil || !slices.Equal(got, s.want) {
					waiting <- fmt.Sprintf("stream %d: %v %v, want %v", s.stream, got, err, s.want)
					return
				}
				waiting <- ""
			}()
		}
		names := strings.Fields(":path cookie accept x-a x-b user-agent x-long-name-of-a-header")
		for i := range 200 {
			switch r.IntN(6) {
			case 0:
				if i > 10 {
					e.Allow(room, blocked)
				}
			case 1, 2:
				var fs []table.Field
				for range r.IntN(6) {
					fs = append(fs, table.Field{Name: names[r.IntN(len(names))], Value: strings.Repeat(string(rune('a'+r.IntN(4))), r.IntN(3)*r.IntN(80))})
				}
				s := sent{int64(4 * i), nil, fs}
				s.block = e.Encode(s.stream, fs, 0)
				blocks = append(blocks, s)
			case 3: // a part comes
				said = append(said, e.Instructions()...)
				n := r.IntN(len(said) + 1)
				rest, err := d.Instruct(slices.Clone(said[:n]))
				if err != nil {
					t.Fatal(seed, err)
				}
				said = append(rest, said[n:]...)
			case 4:
				for _, s := range blocks {
					read(s)
				}
				blocks = nil
			case 5:
				answered = append(answered, d.Answers()...)
				n := r.IntN(len(answered) + 1)
				rest, err := e.Answer(slices.Clone(answered[:n]))
				if err != nil {
					t.Fatal(seed, err)
				}
				answered = append(rest, answered[n:]...)
			}
		}
		for _, s := range blocks {
			read(s)
		}
		if rest, err := d.Instruct(append(said, e.Instructions()...)); err != nil || len(rest) > 0 {
			t.Fatal(seed, rest, err)
		}
		for range waits {
			select {
			case s := <-waiting:
				if s != "" {
					t.Fatal(seed, s)
				}
			case <-time.After(10 * time.Second):
				t.Fatal(seed, "still waits")
			}
		}
		if rest, err := e.Answer(append(answered, d.Answers()...)); err != nil || len(rest) > 0 {
			t.Fatal(seed, rest, err)
		}
	}
}

// TestTableSaves: the second request names what the first had.
func TestTableSaves(t *testing.T) {
	e := table.NewEncoder(1 << 16)
	fs := []table.Field{{Name: ":method", Value: "GET"}, {Name: "user-agent", Value: strings.Repeat("Mozilla ", 9)}, {Name: "x-own", Value: "one"}}
	if b := e.Encode(0, fs, 0); len(b) < 50 || len(e.Instructions()) > 0 {
		t.Errorf("before the settings: %x", b)
	}
	e.Allow(4096, 100)
	if b := e.Encode(4, fs, 1<<20); len(b) < 50 {
		t.Errorf("a full stream got more: %x", b)
	}
	b := e.Encode(8, fs, 0)
	if len(b) != 5 || !bytes.HasPrefix(e.Instructions(), []byte{0x3f, 0xe1, 0x1f}) {
		t.Errorf("%x", b)
	}
	if b := e.Encode(12, fs, 0); len(b) != 5 || len(e.Instructions()) > 0 {
		t.Errorf("again: %x", b)
	}
	if _, err := e.Answer([]byte{0x80 | 16}); err == nil {
		t.Error("an answer for a stream without headers was taken")
	}
	if _, err := e.Answer([]byte{3}); err == nil {
		t.Error("more entries came than there are")
	}
}

func TestTableStops(t *testing.T) {
	d := table.NewDecoder(1000, 1)
	done, end := make(chan struct{}), make(chan error)
	go func() {
		for { // the loop below may have the place for a moment
			if _, err := d.Decode(0, []byte{2, 0, 0x80}, 100, done); err == nil || err == table.ErrStopped {
				end <- err
				return
			}
		}
	}()
	for {
		// The one place is taken as soon as the other waits.
		closed := make(chan struct{})
		close(closed)
		if _, err := d.Decode(4, []byte{2, 0, 0x80}, 100, closed); err != table.ErrStopped {
			if err == nil {
				t.Fatal("read")
			}
			break
		}
	}
	close(done)
	if err := <-end; err != table.ErrStopped {
		t.Error(err)
	}
	// A few bytes can't become many headers.
	if _, err := d.Instruct(append([]byte{0x3f, 0xc9, 0x07, 0x41, 'a', 0x7f, 0xf3, 0x04}, strings.Repeat("x", 754)...)); err != nil {
		t.Fatal(err)
	}
	f, err := d.Decode(8, append([]byte{2, 0}, bytes.Repeat([]byte{0x80}, 1<<16)...), 5000, nil)
	if err != nil || len(f) != 7 {
		t.Error(len(f), err)
	}
}

func FuzzTable(f *testing.F) {
	f.Add([]byte{0x3f, 0xbd, 1, 0x4a, 'a'}, []byte{2, 0, 0x80})
	f.Fuzz(func(t *testing.T, said, block []byte) {
		d := table.NewDecoder(4096, 1)
		_, _ = d.Instruct(said)
		closed := make(chan struct{})
		close(closed)
		got, err := d.Decode(0, block, 1<<16, closed)
		_, _ = table.NewEncoder(4096).Answer(said)
		if len(said) > 0 || len(block) > 1<<10 || len(block) > 1 && block[1]&0x80 != 0 { // the other one ignores a wrong sign
			return
		}
		// Without a table it is what the other package reads.
		next, want := qpack.NewDecoder().Decode(block), []table.Field(nil)
		for {
			f, err2 := next()
			if err2 == io.EOF {
				if err != nil || !slices.Equal(got, want) {
					t.Errorf("%x: %v %v, want %v", block, got, err, want)
				}
				return
			} else if err2 != nil {
				return
			}
			want = append(want, f)
		}
	})
}

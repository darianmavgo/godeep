//go:build !godeep

package gooutside

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// memStream records what the viewer writes on the desktop stream.
type memStream struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (m *memStream) Read(p []byte) (int, error) { return 0, io.EOF }
func (m *memStream) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buf.Write(p)
}
func (m *memStream) Close() error       { return nil }
func (m *memStream) CancelWrite(uint64) {}

func (m *memStream) bytes() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]byte(nil), m.buf.Bytes()...)
}

func TestViewerClickScalesAndReturns(t *testing.T) {
	st := &memStream{}
	view := &desktopView{st: st, jpeg: []byte{0xff, 0xd8}, w: 101, h: 51}
	caps := &captionState{}
	srv := httptest.NewServer(viewerMux(context.Background(), nil, caps, view))
	defer srv.Close()

	res, err := http.Get(srv.URL + "/frame.jpg")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !bytes.Equal(body, view.jpeg) {
		t.Fatalf("frame status=%d body=%v", res.StatusCode, body)
	}

	click, err := http.Post(srv.URL+"/click", "application/json", strings.NewReader(`{"x":10,"y":5}`))
	if err != nil {
		t.Fatal(err)
	}
	click.Body.Close()
	if click.StatusCode != http.StatusNoContent {
		t.Fatalf("click status %d", click.StatusCode)
	}

	r := bytes.NewReader(st.bytes())
	var got []DesktopInput
	for {
		kind, _, _, _, inp, err := ReadDesktopMsg(r)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if kind != DesktopMsgInput || inp == nil {
			t.Fatalf("kind %d", kind)
		}
		got = append(got, *inp)
	}
	if len(got) != 3 || got[0].Kind != "move" || got[1].Kind != "button" || !got[1].Down || got[2].Kind != "button" || got[2].Down {
		t.Fatalf("inputs %+v", got)
	}
	wantX := float32(10 * float64(DesktopAbsMax) / 100)
	wantY := float32(5 * float64(DesktopAbsMax) / 50)
	if got[0].X != wantX || got[0].Y != wantY || got[1].X != wantX || got[2].Y != wantY {
		t.Fatalf("scaled %+v, want x=%v y=%v", got, wantX, wantY)
	}
}

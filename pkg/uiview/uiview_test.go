package uiview

import (
	"context"
	"sync"
	"testing"
	"time"

	qml "godeep/qml/template"
)

// Watch sends the document once, then only patches, and nothing when a
// render is unchanged.
func TestWatch(t *testing.T) {
	var mu sync.Mutex
	title := "off"
	v := &View{
		Name: "t",
		Templates: map[string]Executer{"qml": qml.Must(qml.New("t").Parse(`Column {
    objectName: "root"
    Label { objectName: "title"; text: {{.}} }
}`))},
		Data: func(context.Context) (any, error) { mu.Lock(); defer mu.Unlock(); return title, nil },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	kick := make(chan struct{}, 1)
	frames := make(chan Frame, 10)
	go v.Watch(ctx, "qml", time.Hour, kick, func(f Frame) error { frames <- f; return nil })
	f := <-frames
	if !f.Full || f.Version != 1 {
		t.Fatalf("first frame %+v", f)
	}
	kick <- struct{}{} // unchanged: nothing sent
	mu.Lock()
	title = "on"
	mu.Unlock()
	kick <- struct{}{}
	f = <-frames
	if f.Full || len(f.Patches) != 1 || f.Patches[0].ID != "title" || f.Patches[0].Value != `"on"` || f.Version != 2 {
		t.Fatalf("second frame %+v", f)
	}
}

func TestRegistry(t *testing.T) {
	var r Registry
	if err := r.Add(&View{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	if r.Add(&View{Name: "a"}) == nil || r.Add(&View{Name: "b", Templates: map[string]Executer{"html": nil}}) == nil {
		t.Fatal("bad views accepted")
	}
	if _, err := r.Get("a"); err != nil {
		t.Fatal(err)
	}
}

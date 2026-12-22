package sh

import (
	"image"
	"strings"
	"testing"

	"godeep/kernel/cap"
)

func TestAgyPanelRendersFrame(t *testing.T) {
	_, env, _, ram := filesEnv(t)
	put(t, ram, "work/hello.go", "package main\n")
	env.Cwd = "/ram/work"
	clip := &cap.MemClipboard{}
	clip.Set([]byte("func main() {}"))
	env.Clipboard = clip

	th := gioTheme(deskTheme(t), nil, nil)
	app := newAgyPanelApp(env)(th, func() {}).(*agyPanelApp)
	defer app.Closed()

	d := &appDriver{t: t, app: app, size: image.Pt(560, 680)}
	d.frame()

	// Exercise quick context attachments and re-render without panicking.
	app.attachCWD()
	app.attachClipboard()
	d.frame()

	app.mu.Lock()
	attCount := len(app.attachments)
	var joined strings.Builder
	for _, att := range app.attachments {
		joined.WriteString(att.Body)
		joined.WriteByte('\n')
	}
	app.mu.Unlock()

	if attCount != 2 {
		t.Fatalf("attachments = %d, want 2", attCount)
	}
	got := joined.String()
	if !strings.Contains(got, "/ram/work") || !strings.Contains(got, "hello.go") {
		t.Errorf("CWD attachment missing workspace details: %q", got)
	}
	if !strings.Contains(got, "func main() {}") {
		t.Errorf("Clipboard attachment missing clipboard text: %q", got)
	}
}

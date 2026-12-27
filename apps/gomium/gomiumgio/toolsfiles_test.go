package gomiumgio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// partial is a file of the test's folder that comes in parts.
type partial struct {
	*os.File
	to string
}

func (p partial) Keep() (string, error) {
	return p.to, errors.Join(p.Close(), os.Rename(p.Name(), p.to))
}
func (p partial) Drop() { _ = p.Close(); _ = os.Remove(p.Name()) }

func writeTo(_ context.Context, path string, data []byte, more bool) error {
	if !more {
		return os.WriteFile(path, data, 0o600)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// The developer tools save as Chromium does: the person says where, once for each
// address unless they are asked again, and what comes later goes to the end.
func TestToolsFiles(t *testing.T) {
	dir, asked := t.TempDir(), []string{}
	answer := filepath.Join(dir, "a.har")
	opt := localOptions(new(bool))
	opt.Store = settings.Open(memfs.New("GODEEPDATA"))
	opt.WriteFile = writeTo
	opt.SaveAs = func(_ context.Context, path string) (string, error) {
		asked = append(asked, path)
		return answer, nil
	}
	lastSaved.dir = ""
	f := &toolsFiles{of: &Tab{opt: opt, ctx: t.Context()}}
	save := func(address, text string, ask bool) string {
		done := make(chan string)
		f.save(address, []byte(text), ask, func(path string) { done <- path })
		return <-done
	}
	has := func(name, want string) {
		t.Helper()
		if b, err := os.ReadFile(filepath.Join(dir, name)); string(b) != want {
			t.Errorf("%s has %q, %v; want %q", name, b, err, want)
		}
	}
	add := func(address, text string) {
		done := make(chan bool)
		f.add(address, []byte(text), func() { done <- true })
		<-done
	}
	if got := save("a.test.har", "", true); got != answer {
		t.Errorf("saved at %q", got)
	}
	add("a.test.har", `{"log":`)
	add("a.test.har", `1}`)
	has("a.har", `{"log":1}`)
	save("a.test.har", "new", false)
	has("a.har", "new")
	if len(asked) != 1 || asked[0] != "a.test.har" {
		t.Errorf("asked %q", asked)
	}
	// Again, and in later tools, it begins where that file went before; another file in
	// the folder of the last.
	f = &toolsFiles{of: f.of}
	save("a.test.har", "again", true)
	save("http://a.test/x/script.js?1", "js", false)
	if len(asked) != 3 || asked[1] != answer || asked[2] != filepath.Join(dir, "script.js") {
		t.Errorf("asked %q", asked)
	}
	if answer = ""; save("other", "x", true) != "" {
		t.Error("saved though the person changed their mind")
	}
	f.add("other", []byte("x"), func() { t.Error("added to a file that isn't there") })
	// Where nobody can be asked they go to the downloads, whole.
	opt.SaveAs, opt.WriteFile = nil, nil
	opt.SaveDownload = func(_ context.Context, name string, data []byte) (string, error) {
		return name, os.WriteFile(filepath.Join(dir, name), data, 0o600)
	}
	opt.CreateDownload = func(_ context.Context, name string) (DownloadFile, error) {
		p, err := os.CreateTemp(dir, "part")
		return partial{p, filepath.Join(dir, name)}, err
	}
	f = &toolsFiles{of: &Tab{opt: opt, ctx: t.Context()}}
	save("one.txt", "one", true)
	has("one.txt", "one")
	save("b.har", "", true)
	add("b.har", "1")
	add("b.har", "2")
	f.end("b.har")
	save("gone.har", "", true)
	f.close()
	save("last", "x", true) // what was asked before is done
	has("b.har", "12")
	if l, _ := filepath.Glob(filepath.Join(dir, "part*")); len(l) != 0 {
		t.Errorf("left behind: %q", l)
	}
}

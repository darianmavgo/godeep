package content

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// A file field asks for files, holds them and sends them.
func TestChooseFiles(t *testing.T) {
	asked := make(chan FileAsk, 1)
	give := make(chan []ChosenFile, 1)
	p, err := LoadHTMLWithOptions(context.Background(), "https://a.test/", `<!doctype html><form action=/sent method=post enctype=multipart/form-data>
<label id=l>File <input id=f type=file name=f multiple accept="image/png, .TXT"></label><input id=b type=button onclick="f.click()" value=x></form>
<script>window.log = []; for (const k of ["input", "change", "cancel"]) document.addEventListener(k, (e) => log.push(e.type + e.isTrusted + e.target.files.length + e.target.value))</script>`,
		Options{ViewportWidth: 800, ViewportHeight: 600, ChooseFiles: func(ctx context.Context, ask FileAsk) ([]ChosenFile, error) {
			asked <- ask
			return <-give, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	click := func(id string) {
		t.Helper()
		x, y, w, h, _ := p.Rect(p.Doc.ByID(id))
		p.Click(x+min(w/2, 20), y+h/2, nil)
	}
	choose := func(l ...ChosenFile) {
		t.Helper()
		select {
		case ask := <-asked:
			if !ask.Several || ask.About != "Custom Files" || !slices.Equal(ask.Ends, []string{"png", "txt"}) {
				t.Errorf("asked for %+v", ask)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("nobody was asked for a file")
		}
		give <- l
		for end := time.Now().Add(10 * time.Second); p.choosing && time.Now().Before(end); {
			p.Tick()
			time.Sleep(time.Millisecond)
		}
	}
	click("f")
	choose(ChosenFile{Name: "ä.txt", Modified: 5, Data: []byte("one")}, ChosenFile{Name: "b", Data: []byte{0, 255}})
	click("l")
	choose()
	form := p.collectFormValues(p.Doc.First("form"), nil)
	if len(form) != 2 || form[0].value != "ä.txt" || form[0].file.kind != "text/plain" || string(form[0].file.data) != "one" ||
		form[1].file.kind != "application/octet-stream" || string(form[1].file.data) != "\x00\xff" {
		t.Errorf("the form sends %+v", form)
	}
	click("b") // a script opens it
	choose(ChosenFile{Name: "b", Data: []byte("two")})
	const want = `inputtrue2C:\fakepath\ä.txt,changetrue2C:\fakepath\ä.txt,canceltrue2C:\fakepath\ä.txt,inputtrue1C:\fakepath\b,changetrue1C:\fakepath\b`
	if got, _ := p.Runtime.EvalAny("log.join()"); got != want {
		t.Errorf("events: %v\nwant    %s", got, want)
	}
	p.usedAt.Store(0)
	if _, err := p.Runtime.EvalAny("f.click()"); err != nil || p.choosing || len(p.Console) == 0 || !strings.Contains(p.Console[len(p.Console)-1].Text, "user activation") {
		t.Errorf("a script without a click opened the dialog: %v, %v", err, p.Console)
	}
}

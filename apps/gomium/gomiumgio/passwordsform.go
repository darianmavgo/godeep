package gomiumgio

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"runtime"
	"strconv"
	"strings"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// What changes the passwords at chrome://password-manager: its form, and files
// that come in and go out. What is typed there is read from the page by the
// browser; it is never part of an address, which history and logs may have.

// passwordForm is what the form is about, and what is in it.
type passwordForm struct {
	ID       int64               `json:"id"` // 0: a new one
	Site     string              `json:"site"`
	User     string              `json:"user"`
	Password string              `json:"password"`
	Note     string              `json:"note"`
	Taken    map[string][]string `json:"taken,omitempty"` // user names by origin
}

func (passwordForm) String() string   { return "a password" }
func (passwordForm) GoString() string { return "a password" }

// importNews is what the page says of a file. The passwords in it are of the
// conflicts only.
type importNews struct {
	Name      string      `json:"name"`
	Error     string      `json:"error,omitempty"`
	Conflicts []importRow `json:"conflicts,omitempty"`
	Failed    []importRow `json:"failed,omitempty"`
	Imported  int         `json:"imported"`
	Deletes   bool        `json:"deletes"`

	file *passwordFile
}

type importRow struct {
	Site     string `json:"site"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	Why      string `json:"why,omitempty"`
}

// tellPage calls a function of the browser's own page with v.
func (w *Tab) tellPage(name string, v any) {
	b, err := json.Marshal(v)
	if err != nil || w.web.page == nil {
		return
	}
	w.script(func(p *content.Page, _ *dom.Node) content.ClickResult {
		if p.EnsureJS() == nil {
			_, _ = p.Runtime.Call(name, string(b))
		}
		return content.ClickResult{Changed: true}
	}, func(res content.ClickResult) { w.applyWebResult(res, 0) })
}

// passwordsMore is passwordsDo for what isn't about one that is saved. ok: it was
// that.
func (w *Tab) passwordsMore(ctx context.Context, what string, q url.Values) (to string, done, ok bool) {
	st, at, n := w.opt.Store, builtInURL(w.currentURL()), &w.signs
	sorry := func(s string) (string, bool, bool) {
		w.showActionToast(s, passwordsAnswer)
		return "", true, true
	}
	switch what {
	case "adding":
		all, err := st.WebLoginList(ctx)
		if err != nil {
			return sorry("That didn't work: " + err.Error())
		}
		f := passwordForm{Taken: map[string][]string{}}
		for _, l := range all {
			f.Taken[l.Origin] = append(f.Taken[l.Origin], l.Username)
		}
		w.tellPage("formShows", f)
	case "save":
		w.saveForm()
	case "import":
		w.importFile()
	case "importreplace", "importskip":
		f := n.importing
		if f == nil {
			return at, false, true
		}
		var which []int
		if what == "importreplace" {
			for _, s := range strings.Split(q.Get("which"), ",") {
				if i, err := strconv.Atoi(s); err == nil {
					which = append(which, i)
				}
			}
		}
		w.win.keep("gomium-passwords", func(ctx context.Context) { w.imported(f, st.WebLoginsSave(ctx, f.chosen(which))) })
	case "importcancel", "importdone":
		f := n.importing
		n.importing = nil
		if f != nil && q.Get("delete") == "true" && w.opt.Files != nil && w.opt.Files.Delete != nil {
			if err := w.opt.Files.Delete(f.Path); err != nil {
				w.showActionToast("Couldn't delete "+f.Name, passwordsAnswer)
			}
		}
		if q.Get("view") == "true" {
			at = PasswordsURL
		}
		return at, false, true
	case "export":
		all, err := st.WebLoginsAll(ctx)
		if err == nil {
			err = w.exportPasswords(ctx, all)
		}
		if err != nil {
			return sorry("Can't export passwords. Make sure there is enough space on your device.")
		}
		return sorry("Export successful")
	default:
		return "", false, false
	}
	return "", true, true
}

// saveForm keeps what is in the form.
func (w *Tab) saveForm() {
	st, at, saved := w.opt.Store, builtInURL(w.currentURL()), false
	if w.web.page == nil {
		return
	}
	w.script(func(p *content.Page, _ *dom.Node) (res content.ClickResult) {
		if p.EnsureJS() != nil {
			return
		}
		v, _ := p.Runtime.Call("formValues")
		s, _ := v.(string)
		var f passwordForm
		if json.Unmarshal([]byte(s), &f) != nil || f.Password == "" {
			return
		}
		ctx, cancel := context.WithTimeout(w.ctx, passwordsWaits)
		defer cancel()
		err := keepForm(ctx, st, f)
		if saved = err == nil; !saved {
			why := "That didn't work: " + err.Error()
			if errors.Is(err, settings.ErrLoginExists) {
				why = "You already saved a password with this username for " + siteShown(f.Site)
			}
			_, _ = p.Runtime.Call("formFails", why)
			res.Changed = true
		}
		return
	}, func(res content.ClickResult) {
		if saved {
			w.navigate(at, true)
			return
		}
		w.applyWebResult(res, 0)
	})
}

func keepForm(ctx context.Context, st *settings.Store, f passwordForm) error {
	if len([]rune(f.Note)) > importLong {
		return errors.New("the note is too long")
	}
	if f.ID != 0 {
		return st.WebLoginEdit(ctx, f.ID, f.User, f.Password, f.Note)
	}
	origin, why := importOrigin(f.Site)
	if why != "" {
		return errors.New("not a valid web address")
	}
	known, err := st.WebLoginsOf(ctx, origin)
	if err != nil {
		return err
	}
	l := settings.WebLogin{Note: f.Note}
	l.Origin, l.Username, l.Password = origin, strings.TrimSpace(f.User), f.Password
	for _, k := range known {
		if k.Username == l.Username {
			return settings.ErrLoginExists
		}
	}
	return errors.Join(st.WebLoginSave(ctx, l), st.WebLoginNever(ctx, origin, false))
}

// importFile has the person choose a file, and reads it.
func (w *Tab) importFile() {
	st, choose := w.opt.Store, w.opt.ChooseFiles
	if choose == nil {
		w.showActionToast("There is no dialog to choose files here", passwordsAnswer)
		return
	}
	w.opt.Go("gomium-import", func() {
		files, err := choose(w.ctx, content.FileAsk{About: "CSV Files", Ends: []string{"csv"}})
		if err == nil && len(files) == 0 || w.ctx.Err() != nil {
			return
		}
		if err != nil {
			w.importSays(importNews{Error: "Your passwords weren't imported"})
			return
		}
		ctx, cancel := context.WithTimeout(w.ctx, 5*passwordsWaits)
		defer cancel()
		saved, err := st.WebLoginsAll(ctx)
		if err != nil {
			w.importSays(importNews{Error: "Your passwords weren't imported"})
			return
		}
		f, err := readPasswords(files[0].Data, saved)
		if err != nil {
			why := err.Error()
			if errors.Is(err, errImportShape) {
				why = "Can't import passwords. Check " + files[0].Name + " and make sure it's formatted correctly."
			}
			w.importSays(importNews{Error: why})
			return
		}
		f.Name, f.Path = files[0].Name, files[0].Path
		if len(f.Conflicts) == 0 {
			w.imported(f, st.WebLoginsSave(ctx, f.chosen(nil)))
			return
		}
		news := importNews{file: f}
		for _, l := range f.Conflicts {
			news.Conflicts = append(news.Conflicts, importRow{Site: siteShown(l.Origin), User: l.Username, Password: l.Password})
		}
		w.importSays(news)
	})
}

// imported tells how it went.
func (w *Tab) imported(f *passwordFile, err error) {
	if err != nil {
		w.importSays(importNews{Error: "Your passwords weren't imported"})
		return
	}
	news := importNews{file: f, Name: f.Name, Imported: f.Imported, Deletes: f.Path != "" && w.opt.Files != nil && w.opt.Files.Delete != nil}
	for _, r := range f.Failed {
		news.Failed = append(news.Failed, importRow{Site: r.Site, User: r.User, Why: r.Why})
	}
	w.importSays(news)
}

// importSays has the window show news, whoever calls it.
func (w *Tab) importSays(news importNews) {
	n := &w.signs
	n.mu.Lock()
	n.news = &news
	n.mu.Unlock()
	w.poke()
}

// takeNews shows what importSays was told, if the page is still there for it.
func (w *Tab) takeNews() {
	n := &w.signs
	if w.web.page == nil {
		return
	}
	n.mu.Lock()
	news := n.news
	n.news = nil
	n.mu.Unlock()
	if news == nil || !isPasswords(w.currentURL()) || w.win.driven() {
		return
	}
	n.importing = news.file
	w.tellPage("importShows", news)
}

func (w *Tab) exportPasswords(ctx context.Context, all []settings.WebLogin) error {
	save := w.opt.SaveDownload
	if w.opt.Files != nil && w.opt.Files.SaveOwn != nil {
		save = w.opt.Files.SaveOwn
	}
	if save == nil {
		return errors.New("nothing can save a file here")
	}
	newline := cmp.Or(map[string]string{"windows": "\r\n"}[runtime.GOOS], "\n")
	_, err := save(ctx, "Gomium Passwords.csv", writePasswords(all, newline))
	return err
}

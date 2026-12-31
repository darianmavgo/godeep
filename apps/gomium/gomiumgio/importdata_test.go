package gomiumgio

import (
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

func TestImportDataSettingsPage(t *testing.T) {
	st := settings.Open(memfs.New("test"))
	r := openWith(t, st, SettingsURL)

	// Appearance page has the "Import bookmarks and settings" row.
	if got := r.eval(`document.getElementById("import-data").getAttribute("href")`); got != importDataURL {
		t.Fatalf("import-data href = %q, want %q", got, importDataURL)
	}

	// Opening chrome://settings/importData renders the modal dialog.
	r.win.tab().navigate(importDataURL, true)
	settle(t, r.win)
	r.run()
	if got := r.eval(`document.querySelector("#imp h2").textContent`); got != "Import bookmarks and settings" {
		t.Fatalf("dialog title = %q, want Import bookmarks and settings", got)
	}

	// Importing a Netscape bookmarks HTML file through the file chooser adds bookmarks to godeep.db.
	htmlFile := []byte(`<!DOCTYPE NETSCAPE-Bookmark-file-1>
<DL><p>
  <DT><H3 PERSONAL_TOOLBAR_FOLDER="true">Bookmarks bar</H3>
  <DL><p>
    <DT><A HREF="https://go.dev/">Go</A>
  </DL><p>
</DL><p>`)
	r2 := openWith(t, st, importDataURL, func(opt *Options) {
		opt.ChooseFiles = func(_ context.Context, _ content.FileAsk) ([]content.ChosenFile, error) {
			return []content.ChosenFile{{Name: "bookmarks.html", Data: htmlFile}}, nil
		}
	})
	r2.win.tab().importBookmarksHTML()
	bms, err := st.WebBookmarks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(bms) != 1 || !strings.EqualFold(bms[0].URL, "https://go.dev/") {
		t.Fatalf("stored bookmarks after HTML import = %+v, want https://go.dev/", bms)
	}
}

package devtools

import (
	"cmp"
	"errors"

	"godeep/pkg/web/content"
)

// The file dialogs of a page as clients have them: they can take them, and choose in the
// person's place (content/browser/devtools/protocol/page_handler.cc, InspectorPageAgent).

func init() { Join("Page", newFileDialogs) }

type fileDialogs struct {
	s     *Session
	watch *content.FileWatch // while it takes them
	page  *content.Page      // that watch is with
}

func newFileDialogs(s *Session) Part {
	f := &fileDialogs{s: s}
	return Part{
		Commands: Commands{
			"setInterceptFileChooserDialog": f.intercept,
			"handleFileChooser":             f.handle,
			"disable":                       func(*Call) (any, error) { f.leave(); return nil, nil },
		},
		Page:  func(*content.Page) { f.join() },
		Close: f.leave,
	}
}

func (f *fileDialogs) join() {
	if p := f.s.Page(); f.watch != nil && p != f.page {
		if f.page = p; p != nil {
			p.WatchFiles(f.watch)
		}
	}
}

func (f *fileDialogs) leave() {
	if f.watch != nil && f.page != nil {
		f.page.UnwatchFiles(f.watch)
	}
	f.watch, f.page = nil, nil
}

func (f *fileDialogs) intercept(c *Call) (any, error) {
	var in struct {
		Enabled bool    `json:"enabled"`
		Cancel  *bool   `json:"cancel"`
		Mode    *string `json:"mode"`
	}
	if err := cmp.Or(need(c, "enabled"), c.Bind(&in)); err != nil {
		return nil, err
	}
	switch {
	case in.Cancel != nil && in.Mode != nil:
		return nil, invalid("Cannot specify both 'cancel' and 'mode'")
	case in.Mode != nil && *in.Mode != "handle" && *in.Mode != "cancel":
		return nil, invalid("Invalid mode: must be 'handle' or 'cancel'")
	case !in.Enabled:
		f.leave()
		return nil, nil
	}
	w := &content.FileWatch{Opened: f.opened, Cancel: in.Cancel != nil && *in.Cancel}
	if in.Mode != nil {
		w.Mode = *in.Mode
	}
	if p := f.s.Page(); p != nil {
		for _, o := range p.FileWatches() {
			switch {
			case o == f.watch:
			case w.Mode != "" && o.Mode == "":
				return nil, errors.New("File chooser interception is already enabled without mode in another session")
			case w.Mode == "" && o.Mode != "":
				return nil, errors.New("File chooser interception is already enabled with mode in another session")
			}
		}
	}
	if f.watch != nil && f.page != nil { // a dialog that waits goes on waiting
		*f.watch = *w
		return nil, nil
	}
	f.watch = w
	f.join()
	return nil, nil
}

func (f *fileDialogs) opened(d content.FileDialog) {
	t := f.s.Nodes()
	e := map[string]any{"frameId": t.FrameIDOf(d.Field.Document()), "mode": "selectSingle"}
	if d.Several {
		e["mode"] = "selectMultiple"
	}
	if f.watch.Mode == "" {
		e["backendNodeId"] = t.Backend(d.Field)
	} else {
		e["type"] = "openFile"
	}
	if d.ID != "" {
		e["requestId"] = d.ID
	}
	f.s.Event("Page.fileChooserOpened", e)
}

func (f *fileDialogs) handle(c *Call) (any, error) {
	var in struct {
		RequestID string   `json:"requestId"`
		Action    string   `json:"action"`
		Paths     []string `json:"paths"`
	}
	if err := cmp.Or(need(c, "requestId"), need(c, "action"), c.Bind(&in)); err != nil {
		return nil, err
	}
	switch in.Action {
	case "accept":
		if len(in.Paths) == 0 {
			return nil, invalid("Paths must be provided and non-empty when action is 'accept'")
		}
		for i, at := range in.Paths {
			path, err := content.FilePath(at)
			if err != nil {
				return nil, invalid("%s", err)
			}
			in.Paths[i] = path
		}
	case "cancel":
		in.Paths = nil
	default:
		return nil, invalid("Invalid action: must be 'accept' or 'cancel'")
	}
	if f.watch == nil || f.watch.Mode != "handle" || f.page == nil {
		return nil, invalid("No file chooser dialog is open")
	}
	if err := f.page.AnswerFiles(in.RequestID, in.Paths); err != nil {
		return nil, invalid("%s", err)
	}
	return nil, nil
}

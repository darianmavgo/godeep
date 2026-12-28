package devtools

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"godeep/pkg/web/content"
)

// The file dialogs of a page, which a client may answer instead of the person
// (Page.setInterceptFileChooserDialog, page_handler.cc and inspector_page_agent.cc).

func init() { Join("Page", newFileDialogs) }

type fileDialogs struct {
	s      *Session
	tells  bool   // of all, also those that the person answers
	mode   string // "": the person answers; "old": without a mode; "handle"; "cancel"
	closes bool   // of "old": the page hears that nothing was chosen
	stop   func()

	mu   sync.Mutex
	open *content.FileChooser
	id   string // of open
}

func newFileDialogs(s *Session) Part {
	f := &fileDialogs{s: s}
	return Part{
		Commands: Commands{
			"enable":                        f.enable,
			"disable":                       func(*Call) (any, error) { f.tells, f.mode = false, ""; f.leave(); f.watch(); return nil, nil },
			"setInterceptFileChooserDialog": f.intercept,
			"handleFileChooser":             f.handle,
		},
		Page: func(*content.Page) {
			f.stop = nil // it went with the page
			f.leave()
			f.watch()
		},
		Close: func() {
			f.tells, f.mode = false, ""
			f.leave()
			f.watch()
		},
	}
}

func (f *fileDialogs) enable(c *Call) (any, error) {
	var in struct {
		Tells bool `json:"enableFileChooserOpenedEvent"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	f.tells = in.Tells
	f.watch()
	return nil, nil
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
	mode := "old"
	if in.Mode != nil {
		if mode = *in.Mode; in.Cancel != nil {
			return nil, invalid("Cannot specify both 'cancel' and 'mode'")
		} else if mode != "handle" && mode != "cancel" {
			return nil, invalid("Invalid mode: must be 'handle' or 'cancel'")
		}
	}
	if !in.Enabled {
		mode = ""
	}
	f.mode, f.closes = mode, in.Cancel != nil && *in.Cancel
	if mode != "handle" {
		f.leave()
	}
	f.watch()
	return nil, nil
}

// watch listens to the page if there is a reason to.
func (f *fileDialogs) watch() {
	if f.stop != nil {
		f.stop()
		f.stop = nil
	}
	if p := f.s.page; p != nil && (f.tells || f.mode != "") {
		mode, closes := f.mode, f.closes
		f.stop = p.TakeFiles(func(c *content.FileChooser) bool { return f.opens(c, mode, closes) })
	}
}

func (f *fileDialogs) opens(c *content.FileChooser, mode string, closes bool) bool {
	m := map[string]any{"frameId": f.s.frameID(c.Page.FrameID()), "mode": "selectSingle"}
	if c.Several {
		m["mode"] = "selectMultiple"
	}
	if mode == "" || mode == "old" {
		m["backendNodeId"] = f.s.Nodes().Backend(c.Node)
		f.s.Event("Page.fileChooserOpened", m)
		if mode == "old" && closes {
			c.Choose()
		} else if mode == "old" {
			c.Drop()
		}
		return mode == "old"
	}
	if m["type"] = "openFile"; c.Folder {
		m["type"] = "directory"
	}
	if mode == "cancel" {
		c.Choose()
	} else {
		id := newSessionID()
		m["requestId"] = id
		f.mu.Lock()
		f.open, f.id = c, id
		f.mu.Unlock()
	}
	f.s.Event("Page.fileChooserOpened", m)
	return true
}

// take is the dialog that waits for this client, which it forgets.
func (f *fileDialogs) take() *content.FileChooser {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.open
	f.open, f.id = nil, ""
	return c
}

func (f *fileDialogs) leave() {
	if c := f.take(); c != nil {
		c.Leave()
	}
}

func (f *fileDialogs) handle(c *Call) (any, error) {
	var in struct {
		ID     string   `json:"requestId"`
		Action string   `json:"action"`
		Paths  []string `json:"paths"`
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
			if wrong := wrongPath(at); wrong != "" {
				return nil, invalid("%s", wrong)
			}
			in.Paths[i] = filepath.FromSlash(at)
		}
	case "cancel":
		in.Paths = nil
	default:
		return nil, invalid("Invalid action: must be 'accept' or 'cancel'")
	}
	f.mu.Lock()
	open, id := f.open, f.id
	f.mu.Unlock()
	if open == nil || !open.Open() {
		return nil, invalid("No file chooser dialog is open")
	}
	if id != in.ID {
		return nil, invalid("Invalid file chooser requestId")
	}
	f.take()
	if !fitsDialog(open, in.Paths) {
		in.Paths = nil // as if it was closed
	}
	open.Choose(in.Paths...)
	return nil, nil
}

// wrongPath says what is wrong with a path that a client chooses, as
// ParseDevToolsFileChooserPath does; "": nothing.
func wrongPath(at string) string {
	if strings.ContainsRune(at, 0) {
		return "Paths must not contain null characters"
	}
	windows := filepath.Separator == '\\'
	at = filepath.FromSlash(at)
	if !filepath.IsAbs(at) {
		return "Paths must be absolute"
	}
	if windows && (strings.HasPrefix(at, `\\?\`) || strings.HasPrefix(at, `\\.\`)) {
		return `Paths must not start with '\\?\' or '\\.\'`
	}
	l := strings.Split(at, string(filepath.Separator))
	if slices.Contains(l, ".") || slices.Contains(l, "..") {
		return "Paths must not contain '.' or '..' components"
	}
	for i, part := range l {
		switch {
		case !windows || part == "" || i == 0 && len(part) == 2 && part[1] == ':':
		case strings.Contains(part, ":"):
			return "Paths must not contain ':' outside of the drive letter"
		case strings.HasSuffix(part, ".") || strings.HasSuffix(part, " "):
			return "Paths must not contain components that end with '.' or ' '"
		}
	}
	return ""
}

// fitsDialog reports whether paths can be chosen in c.
func fitsDialog(c *content.FileChooser, paths []string) bool {
	if len(paths) > 1 && !c.Several {
		return false
	}
	return !slices.ContainsFunc(paths, func(at string) bool {
		i, err := os.Stat(at)
		return err != nil || i.IsDir() != c.Folder || !c.Folder && os.IsPathSeparator(at[len(at)-1])
	})
}

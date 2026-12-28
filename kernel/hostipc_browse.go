package kernel

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/darianmavgo/hostui/uiview"
)

// The Files and Devices views. Like Focus, godeep renders them and the
// native UI only shows what it is given.

var (
	filesTemplates   = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("files") })
	devicesTemplates = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("devices") })
)

// browseState is the directory or file the Files view is showing.
// An empty path is the volume list.
type browseState struct {
	mu   sync.Mutex
	path string
}

func (b *browseState) get() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.path
}

func (b *browseState) set(path string) {
	b.mu.Lock()
	b.path = strings.TrimSpace(path)
	b.mu.Unlock()
}

// parentVFS is the directory that contains path. A volume root goes back
// to the volume list; the volume list stays put.
func parentVFS(path string) string {
	path = strings.TrimSpace(path)
	vol, rel, ok := strings.Cut(path, ":")
	if !ok || vol == "" {
		return ""
	}
	rel = strings.Trim(rel, "/")
	if rel == "" || rel == "." {
		return ""
	}
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return vol + ":" + rel[:i]
	}
	return vol + ":"
}

type browseRow struct {
	Name, Meta, ID string
}

type filesViewData struct {
	Path, Note, Body string
	CanUp, ShowBody  bool
	Entries          []browseRow
}

const filesPreview = 4000

func (s *hostIPCService) filesView() *uiview.View {
	return &uiview.View{
		Name:      "files",
		Templates: filesTemplates(),
		Data: func(ctx context.Context) (any, error) {
			return s.filesData(ctx), nil
		},
		Input: func(_ context.Context, id, event, value string) (string, error) {
			if s.browse == nil {
				s.browse = &browseState{}
			}
			switch {
			case id == "up" && event == "click":
				s.browse.set(parentVFS(s.browse.get()))
			case id == "path" && event == "submit":
				s.browse.set(value)
			case id == "volumes" && event == "click":
				s.browse.set("")
			case strings.HasPrefix(id, "e_") && event == "click":
				raw, err := hex.DecodeString(strings.TrimPrefix(id, "e_"))
				if err != nil {
					return "", fmt.Errorf("files view: bad id %s", id)
				}
				s.browse.set(string(raw))
			}
			return "", nil
		},
	}
}

func (s *hostIPCService) filesData(ctx context.Context) filesViewData {
	if s.browse == nil {
		s.browse = &browseState{}
	}
	path := s.browse.get()
	d := filesViewData{Path: path, CanUp: path != ""}
	if d.Path == "" {
		d.Path = "volumes"
	}
	dir, err := s.readDir(ctx, path)
	if err == nil {
		const maxEntries = 400
		n := len(dir.Entries)
		if n > maxEntries {
			d.Note = fmt.Sprintf("Showing %d of %d entries.", maxEntries, n)
			dir.Entries = dir.Entries[:maxEntries]
		}
		for _, e := range dir.Entries {
			meta := e.Mode
			if e.IsDir {
				meta = "directory"
			} else if e.Size > 0 || meta == "" {
				meta = formatBytes(e.Size)
			}
			d.Entries = append(d.Entries, browseRow{Name: e.Name, Meta: meta, ID: hex.EncodeToString([]byte(e.Path))})
		}
		if len(d.Entries) == 0 && d.Note == "" {
			d.Note = "Empty."
		}
		return d
	}
	file, ferr := s.readFile(ctx, path)
	if ferr != nil {
		d.Note = err.Error()
		return d
	}
	d.ShowBody = true
	if file.IsBinary {
		d.Body = fmt.Sprintf("Binary file, %d bytes.", file.Size)
		return d
	}
	body := file.Text
	if len(body) > filesPreview {
		body = body[:filesPreview]
		for len(body) > 0 && !utf8.RuneStart(body[len(body)-1]) {
			body = body[:len(body)-1]
		}
		d.Note = fmt.Sprintf("Showing the first part of %d bytes.", file.Size)
	} else if file.Truncated {
		d.Note = fmt.Sprintf("Showing the first part of %d bytes.", file.Size)
	}
	d.Body = body
	return d
}

func formatBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
}

type devicesViewData struct {
	Devices, Ports, Features []browseRow
	Note                     string
}

func (s *hostIPCService) devicesView() *uiview.View {
	return &uiview.View{
		Name:      "devices",
		Templates: devicesTemplates(),
		Data: func(ctx context.Context) (any, error) {
			cat := s.buildCatalog(ctx)
			d := devicesViewData{}
			for _, dv := range cat.Devices {
				detail := dv.State
				if dv.Compatible != "" {
					detail = dv.Compatible + " · " + detail
				}
				if dv.Pid != 0 {
					detail = fmt.Sprintf("%s · pid %d", detail, dv.Pid)
				}
				if dv.Restarts > 0 {
					detail = fmt.Sprintf("%s · %d restarts", detail, dv.Restarts)
				}
				d.Devices = append(d.Devices, browseRow{Name: dv.Name, Meta: detail, ID: hex.EncodeToString([]byte("d" + dv.Name))})
			}
			for _, p := range cat.Ports {
				d.Ports = append(d.Ports, browseRow{
					Name: p.Name,
					Meta: fmt.Sprintf("%s · %d calls · %d servers", p.Type, p.Calls, p.Servers),
					ID:   hex.EncodeToString([]byte("p" + p.Name)),
				})
			}
			for _, f := range cat.Features {
				meta := f.State
				if f.Help != "" {
					meta = f.State + " — " + f.Help
				}
				d.Features = append(d.Features, browseRow{Name: f.Name, Meta: meta, ID: hex.EncodeToString([]byte("f" + f.Name))})
			}
			if len(d.Devices) == 0 && len(d.Ports) == 0 && len(d.Features) == 0 {
				d.Note = "Nothing registered yet."
			}
			return d, nil
		},
	}
}

package devtools

import (
	"errors"
	"sync"

	"godeep/pkg/web/content"
)

// The files that tabs save, in Browser and in Page (BrowserHandler and PageHandler).

func init() {
	Join("Browser", newDownloads)
	Join("Page", newPageDownloads)
}

// downloads is what a session has to do with them.
type downloads struct {
	s    *Session
	back map[*content.BroadcastBus]func() // ends what it said of where files go
	ears map[*content.BroadcastBus]*downloadEars
}

// downloadEars pass on what is told of the files that begin while they listen.
type downloadEars struct {
	mu     sync.Mutex
	stop   func()
	follow map[string]bool
	over   bool
}

// earsFor has s tell its client of the files of b in the events of domain: those of its tab,
// or all if it is with the browser.
func (s *Session) earsFor(b *content.BroadcastBus, domain string) *downloadEars {
	e := &downloadEars{follow: map[string]bool{}}
	tab := ""
	if s.whole() == nil {
		tab = s.FrameID()
	}
	e.stop = b.Downloads().Hear(func(d content.Download) {
		e.mu.Lock()
		defer e.mu.Unlock()
		switch {
		case e.over:
		case d.Begins && (tab == "" || d.Tab == tab):
			e.follow[d.ID] = true
			s.Event(domain+".downloadWillBegin", map[string]any{"frameId": d.Frame, "guid": d.ID, "url": d.URL, "suggestedFilename": d.Name})
		case !d.Begins && e.follow[d.ID]:
			m := map[string]any{"guid": d.ID, "totalBytes": d.Total, "receivedBytes": d.Got, "state": d.State}
			if domain == "Browser" && d.Path != "" {
				m["filePath"] = d.Path
			}
			s.Event(domain+".downloadProgress", m)
			if d.State != "inProgress" {
				delete(e.follow, d.ID)
			}
		}
	})
	return e
}

func (e *downloadEars) end() {
	e.stop()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.over = true
}

func newDownloads(s *Session) Part {
	d := &downloads{s: s, back: map[*content.BroadcastBus]func(){}, ears: map[*content.BroadcastBus]*downloadEars{}}
	return Part{
		Commands: Commands{
			"setDownloadBehavior": func(c *Call) (any, error) {
				var in struct {
					Context string `json:"browserContextId"`
					Events  bool   `json:"eventsEnabled"`
				}
				if err := c.Bind(&in); err != nil {
					return nil, err
				}
				return s.inProfile(c, in.Context, func(b *content.BroadcastBus) error {
					if err := d.send(c, b); err != nil {
						return err
					}
					if !in.Events {
						d.deaf()
					} else if d.ears[b] == nil {
						d.ears[b] = s.earsFor(b, "Browser")
					}
					return nil
				})
			},
			"cancelDownload": func(c *Call) (any, error) {
				var in struct {
					Context string `json:"browserContextId"`
					GUID    string
				}
				if err := c.Bind(&in); err != nil {
					return nil, err
				}
				return s.inProfile(c, in.Context, func(b *content.BroadcastBus) error {
					if !b.Downloads().Cancel(in.GUID) {
						return invalid("No download item found for the given GUID")
					}
					return nil
				})
			},
		},
		Close: d.close,
	}
}

// send has the files of b go where the client wants them.
func (d *downloads) send(c *Call, b *content.BroadcastBus) error {
	var in struct {
		Behavior     string
		DownloadPath *string
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	way := content.DownloadWay{How: in.Behavior}
	switch in.Behavior {
	case "allow", "allowAndName":
		if in.DownloadPath == nil {
			return invalid("downloadPath not provided")
		}
		way.Folder = *in.DownloadPath
	case "default":
		way.How = ""
	}
	d.back[b] = b.Downloads().Send(way)
	return nil
}

func (d *downloads) deaf() {
	for b, e := range d.ears {
		e.end()
		delete(d.ears, b)
	}
}

func (d *downloads) close() {
	d.deaf()
	for b, back := range d.back {
		back()
		delete(d.back, b)
	}
}

func newPageDownloads(s *Session) Part {
	d := &downloads{s: s, back: map[*content.BroadcastBus]func(){}, ears: map[*content.BroadcastBus]*downloadEars{}}
	on := false
	hear := func(p *content.Page) {
		if on && p != nil && p.Shared() != nil && d.ears[p.Shared()] == nil {
			d.ears[p.Shared()] = s.earsFor(p.Shared(), "Page")
		}
	}
	return Part{
		Commands: Commands{
			"enable":  func(c *Call) (any, error) { on = true; hear(c.Page); return nil, nil },
			"disable": func(*Call) (any, error) { on = false; d.deaf(); return nil, nil },
			"setDownloadBehavior": func(c *Call) (any, error) {
				if c.Page == nil || c.Page.Shared() == nil {
					return nil, errors.New("Could not fetch browser context")
				}
				return nil, d.send(c, c.Page.Shared())
			},
		},
		Page:  hear,
		Close: d.close,
	}
}

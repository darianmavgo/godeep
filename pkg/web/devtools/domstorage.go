package devtools

import (
	"cmp"

	"godeep/pkg/web/content"
)

// DOMStorage is localStorage and sessionStorage
// (blink/renderer/modules/storage/inspector_dom_storage_agent.cc).

func init() { Register("DOMStorage", newDOMStorage) }

type domStorage struct {
	s    *Session
	on   bool
	stop func()
}

type storageID struct {
	SecurityOrigin string `json:"securityOrigin,omitempty"`
	StorageKey     string `json:"storageKey,omitempty"`
	IsLocalStorage bool   `json:"isLocalStorage"`
}

type storageCall struct {
	StorageID storageID `json:"storageId"`
	Key       pageText  `json:"key"`
	Value     pageText  `json:"value"`
}

func newDOMStorage(s *Session) Part {
	d := &domStorage{s: s}
	change := func(op string, args func(*storageCall) []string) Command {
		return func(c *Call) (any, error) {
			in, p, err := d.at(c)
			if err != nil {
				return nil, err
			}
			return nil, p.Store(in.StorageID.IsLocalStorage, op, args(in)...)
		}
	}
	return Part{
		Commands: Commands{
			"enable":               func(*Call) (any, error) { d.on = true; d.watch(s.page); return nil, nil },
			"disable":              func(*Call) (any, error) { d.on = false; d.watch(nil); return nil, nil },
			"getDOMStorageItems":   d.items,
			"setDOMStorageItem":    change("setItem", func(in *storageCall) []string { return []string{string(in.Key), string(in.Value)} }),
			"removeDOMStorageItem": change("removeItem", func(in *storageCall) []string { return []string{string(in.Key)} }),
			"clear":                change("clear", func(*storageCall) []string { return nil }),
		},
		Page: func(p *content.Page) {
			if d.on {
				d.watch(p)
			}
		},
		Close: func() { d.watch(nil) },
	}
}

func (d *domStorage) watch(p *content.Page) {
	if d.stop != nil {
		d.stop()
		d.stop = nil
	}
	if p != nil {
		d.stop = p.WatchStorage(d.changed)
	}
}

// at finds the page, of the tab or in one of its frames, whose storage c is for.
func (d *domStorage) at(c *Call) (*storageCall, *content.Page, error) {
	in := &storageCall{}
	if err := c.Bind(in); err != nil {
		return nil, nil, err
	}
	if d.s.page != nil {
		for _, p := range d.s.page.Tree() {
			if id := in.StorageID; id.StorageKey != "" && p.StorageKey() == id.StorageKey || id.StorageKey == "" && id.SecurityOrigin == cmp.Or(content.OriginOf(p.StorageKey()), p.Origin()) {
				if p.StorageKey() == "" {
					which := "session"
					if id.IsLocalStorage {
						which = "local"
					}
					return nil, nil, &Error{Code: serverError, Message: "Security origin cannot access " + which + " storage"}
				}
				return in, p, nil
			}
		}
	}
	return nil, nil, &Error{Code: serverError, Message: "Frame not found for the given storage id"}
}

func (d *domStorage) items(c *Call) (any, error) {
	in, p, err := d.at(c)
	if err != nil {
		return nil, err
	}
	entries := [][2]pageText{}
	for _, e := range p.Stored(in.StorageID.IsLocalStorage) {
		entries = append(entries, [2]pageText{pageText(e[0]), pageText(e[1])})
	}
	return map[string]any{"entries": entries}, nil
}

// changed comes from any goroutine.
func (d *domStorage) changed(c content.StorageChange) {
	of := map[string]any{"storageId": storageID{SecurityOrigin: content.OriginOf(c.Key), StorageKey: c.Key, IsLocalStorage: c.Local}}
	event := "domStorageItemUpdated"
	switch {
	case c.Name == nil:
		event = "domStorageItemsCleared"
	case c.New == nil:
		event = "domStorageItemRemoved"
	case c.Old == nil:
		event = "domStorageItemAdded"
	}
	if c.Name != nil {
		of["key"] = pageText(*c.Name)
	}
	if c.New != nil {
		of["newValue"] = pageText(*c.New)
		if c.Old != nil {
			of["oldValue"] = pageText(*c.Old)
		}
	}
	d.s.Event("DOMStorage."+event, of)
}

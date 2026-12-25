package devtools

import "godeep/pkg/web/content"

// Storage is what a site keeps, all kinds together
// (content/browser/devtools/protocol/storage_handler.cc). Its commands for cookies
// are in cookies.go.

func init() { Register("Storage", newStorage) }

type storage struct{ s *Session }

func newStorage(s *Session) Part {
	t := &storage{s}
	return Part{Commands: Commands{
		"getStorageKey":         t.key,
		"getStorageKeyForFrame": t.key,
	}}
}

// frame is the page in the frame with an id, or nil.
func (s *Session) pageOf(frame string) *content.Page {
	if s.page != nil && frame == s.FrameID() {
		return s.page
	}
	return nil
}

func (t *storage) key(c *Call) (any, error) {
	var in struct {
		FrameID *string `json:"frameId"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if in.FrameID == nil {
		return nil, invalid("Target is not a supported worker type for storage inspection.")
	}
	p := t.s.pageOf(*in.FrameID)
	if p == nil {
		return nil, invalid("Frame tree node for given frame not found")
	}
	key := p.StorageKey()
	if key == "" {
		return nil, &Error{Code: serverError, Message: "Frame corresponds to an opaque origin and its storage key cannot be serialized"}
	}
	return map[string]any{"storageKey": key}, nil
}

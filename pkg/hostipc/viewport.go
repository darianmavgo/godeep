package hostipc

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// DirtyRect describes the damaged region of a ViewportSurface frame.
type DirtyRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// FrameNotice is sent over hostipc (e.g. as a FrameData JSON payload) to
// notify a native shell that a new RGBA8 frame is ready in a shared file.
type FrameNotice struct {
	SurfaceID string    `json:"surface_id"`
	Path      string    `json:"path"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	Scale     float64   `json:"scale"`
	DirtyRect DirtyRect `json:"dirty_rect"`
	Seq       uint64    `json:"seq"`
}

// Encode serializes the FrameNotice to JSON bytes for transport over hostipc.
func (n FrameNotice) Encode() ([]byte, error) {
	return json.Marshal(n)
}

// DecodeFrameNotice decodes a FrameNotice from JSON bytes.
func DecodeFrameNotice(data []byte) (FrameNotice, error) {
	var n FrameNotice
	err := json.Unmarshal(data, &n)
	return n, err
}

// ViewportSurface manages a double-buffered raw RGBA8 shared-file surface
// for zero-PNG-overhead blitting to macOS, Windows, Linux, and iOS shells.
type ViewportSurface struct {
	mu        sync.Mutex
	id        string
	dir       string
	bufIndex  int
	seq       uint64
	width     int
	height    int
	scale     float64
}

// NewViewportSurface creates a double-buffered ViewportSurface backed by
// files in dir (or os.TempDir() if dir is empty).
func NewViewportSurface(id, dir string) (*ViewportSurface, error) {
	if id == "" {
		id = "gofar"
	}
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "godeep-surfaces")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("hostipc: mkdir surface dir: %w", err)
	}
	return &ViewportSurface{
		id:    id,
		dir:   dir,
		scale: 1.0,
	}, nil
}

// WriteFrame writes raw RGBA8 pixels to the back buffer file and returns a
// FrameNotice pointing to it.
func (s *ViewportSurface) WriteFrame(rgba []byte, width, height int, scale float64, dirty DirtyRect) (FrameNotice, error) {
	if width <= 0 || height <= 0 {
		return FrameNotice{}, fmt.Errorf("hostipc: invalid dimensions %dx%d", width, height)
	}
	expected := width * height * 4
	if len(rgba) < expected {
		return FrameNotice{}, fmt.Errorf("hostipc: rgba buffer too short (%d < %d)", len(rgba), expected)
	}
	if scale <= 0 {
		scale = 1.0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.bufIndex = 1 - s.bufIndex
	s.seq++
	s.width = width
	s.height = height
	s.scale = scale

	path := filepath.Join(s.dir, fmt.Sprintf("%s.%d.rgba", s.id, s.bufIndex))
	if err := os.WriteFile(path, rgba[:expected], 0o644); err != nil {
		return FrameNotice{}, fmt.Errorf("hostipc: write surface frame: %w", err)
	}

	if dirty.Width == 0 && dirty.Height == 0 {
		dirty = DirtyRect{X: 0, Y: 0, Width: width, Height: height}
	}

	return FrameNotice{
		SurfaceID: s.id,
		Path:      path,
		Width:     width,
		Height:    height,
		Scale:     scale,
		DirtyRect: dirty,
		Seq:       s.seq,
	}, nil
}

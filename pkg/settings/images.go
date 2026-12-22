package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ncruces/go-sqlite3"
)

// StyleSheet is a desktop style kept in godeep.db (namespace
// desktop.styles, key: the style's name): the .gss text and where it came
// from. Its pictures are in the images table under the same name
// (s.Images(name)), and its background-image names one of them.
type StyleSheet struct {
	GSS      string `json:"gss"`                // the sheet (kernel/style)
	Source   string `json:"source,omitempty"`   // omarchy, hand, …
	Theme    string `json:"theme,omitempty"`    // the source's theme name (tokyo-night)
	Captured string `json:"captured,omitempty"` // when, RFC 3339
}

// Images is one namespace of the images table: pictures a style or an app
// keeps, as WebP, PNG or JPEG. WebP is preferred: a PNG or JPEG is
// converted (lossless) only when that makes it smaller, so a picture is
// never stored worse or bigger than it came (a JPEG usually stays JPEG).
// Unlike Cache, nothing evicts them.
type Images struct {
	s  *Store
	ns string
}

// Images is namespace ns of the images table (a style's name, for its
// wallpapers).
func (s *Store) Images(ns string) Images { return Images{s, ns} }

// Image is one stored picture.
type Image struct {
	Name          string
	MIME          string
	Width, Height int
	Data          []byte // WebP, PNG or JPEG (MIME); nil from List
	Size          int64
	Meta          json.RawMessage
	Updated       time.Time
}

// Put stores img under img.Name, replacing what was there.
func (im Images) Put(ctx context.Context, img Image) error {
	if im.ns == "" || img.Name == "" || len(img.Data) == 0 {
		return errors.New("settings: images: empty namespace, name or data")
	}
	if img.MIME = PictureMIME(img.Data); img.MIME == "" {
		return fmt.Errorf("settings: image %s/%s: not WebP, PNG or JPEG", im.ns, img.Name)
	}
	meta := img.Meta
	if len(meta) == 0 {
		meta = json.RawMessage("{}")
	}
	return im.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`INSERT OR REPLACE INTO images (ns, name, mime, width, height, data, size, meta, updated) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, im.ns)
		st.BindText(2, img.Name)
		st.BindText(3, img.MIME)
		st.BindInt64(4, int64(img.Width))
		st.BindInt64(5, int64(img.Height))
		st.BindBlob(6, img.Data)
		st.BindInt64(7, int64(len(img.Data)))
		st.BindText(8, string(meta))
		st.BindText(9, time.Now().UTC().Format(time.RFC3339Nano))
		if err := st.Exec(); err != nil {
			return fmt.Errorf("settings: image %s/%s: %w", im.ns, img.Name, err)
		}
		return nil
	})
}

const imageCols = `name, mime, width, height, size, meta, updated`

func scanImage(st *sqlite3.Stmt) Image {
	img := Image{
		Name:   st.ColumnText(0),
		MIME:   st.ColumnText(1),
		Width:  st.ColumnInt(2),
		Height: st.ColumnInt(3),
		Size:   st.ColumnInt64(4),
		Meta:   json.RawMessage(st.ColumnText(5)),
	}
	img.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(6))
	return img
}

// Get returns the picture name, with its data; false if there is none.
func (im Images) Get(ctx context.Context, name string) (Image, bool, error) {
	var img Image
	found := false
	err := im.s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ` + imageCols + `, data FROM images WHERE ns = ? AND name = ?`)
		if err != nil {
			if noTable(err) {
				return nil // a database from before migration 12
			}
			return err
		}
		defer st.Close()
		st.BindText(1, im.ns)
		st.BindText(2, name)
		if st.Step() {
			found = true
			img = scanImage(st)
			img.Data = append([]byte{}, st.ColumnRawBlob(7)...)
		}
		return st.Err()
	})
	return img, found, err
}

// List returns the namespace's pictures by name, without their data.
func (im Images) List(ctx context.Context) ([]Image, error) {
	var out []Image
	err := im.s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ` + imageCols + ` FROM images WHERE ns = ? ORDER BY name`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		st.BindText(1, im.ns)
		for st.Step() {
			out = append(out, scanImage(st))
		}
		return st.Err()
	})
	return out, err
}

// Delete removes name (nothing there is not an error).
func (im Images) Delete(ctx context.Context, name string) error {
	return im.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM images WHERE ns = ? AND name = ?`, im.ns, name)
	})
}

// Clear empties the namespace.
func (im Images) Clear(ctx context.Context) error {
	return im.s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM images WHERE ns = ?`, im.ns)
	})
}

// ImageNamespaces returns every image namespace in the database, sorted by name.
func (s *Store) ImageNamespaces(ctx context.Context) ([]string, error) {
	var out []string
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ns FROM images GROUP BY ns ORDER BY ns`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		for st.Step() {
			out = append(out, st.ColumnText(0))
		}
		return st.Err()
	})
	return out, err
}

// StoredImage is one image row across all namespaces (without its bytes).
type StoredImage struct {
	Namespace string
	Image
}

// AllImages returns metadata for every picture in the images table, sorted by
// namespace and name, without loading the image bytes.
func (s *Store) AllImages(ctx context.Context) ([]StoredImage, error) {
	var out []StoredImage
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ns, ` + imageCols + ` FROM images ORDER BY ns, name`)
		if err != nil {
			if noTable(err) {
				return nil
			}
			return err
		}
		defer st.Close()
		for st.Step() {
			im := Image{
				Name:   st.ColumnText(1),
				MIME:   st.ColumnText(2),
				Width:  st.ColumnInt(3),
				Height: st.ColumnInt(4),
				Size:   st.ColumnInt64(5),
				Meta:   json.RawMessage(st.ColumnText(6)),
			}
			im.Updated, _ = time.Parse(time.RFC3339Nano, st.ColumnText(7))
			out = append(out, StoredImage{Namespace: st.ColumnText(0), Image: im})
		}
		return st.Err()
	})
	return out, err
}

// IsWebP reports whether data starts like a WebP file (RIFF....WEBP).
func IsWebP(data []byte) bool {
	return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

// PictureMIME is data's type by its first bytes: image/webp, image/png,
// image/jpeg, or "" for anything else.
func PictureMIME(data []byte) string {
	switch {
	case IsWebP(data):
		return "image/webp"
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	}
	return ""
}

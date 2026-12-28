package main

import (
	"cmp"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
	_ "modernc.org/sqlite"

	"github.com/darianmavgo/gomium/web/debuglog"
)

// readStorage reads what pages have in their storage at the end, which is in none
// of Chromium's logs, from the profile of a Chromium that was closed: two
// databases of SQLite (components/services/storage/dom_storage/sqlite).
func readStorage(profile string, whole bool, offset float64) (out []ticks, err error) {
	at := float64(time.Now().UnixMicro())/1000 - offset
	for _, s := range []struct{ which, file, query string }{
		{"local", "LocalStorage", "SELECT CAST(storage_key AS TEXT), key, value_compression_type, value FROM maps JOIN map_entries ON map_id = row_id ORDER BY 1, 2"},
		{"session", "SessionStorage", "SELECT CAST(storage_key AS TEXT), key, value_compression_type, value FROM session_metadata JOIN map_entries USING (map_id) ORDER BY 1, 2"},
	} {
		path := filepath.Join(profile, "Default", s.file)
		if i, serr := os.Stat(path); serr != nil || i.Size() == 0 { // nothing was stored
			continue
		}
		err = errors.Join(err, func() error {
			db, err := sql.Open("sqlite", path)
			if err != nil {
				return err
			}
			defer db.Close()
			rows, err := db.Query(s.query)
			if err != nil {
				return fmt.Errorf("%s: %w", s.file, err)
			}
			defer rows.Close()
			for rows.Next() {
				var origin string
				var key, value []byte
				var packed int
				if err := rows.Scan(&origin, &key, &packed, &value); err != nil {
					return err
				}
				if !strings.HasPrefix(origin, "http") { // Chromium's own page
					continue
				}
				if value, err = unpacked(packed, value); err != nil {
					return fmt.Errorf("%s: %w", s.file, err)
				}
				name, text := string(key), fromUTF16(value)
				if s.which == "local" {
					name, text = fromLocal(key), fromLocal(value)
				}
				facts := []string{"of", hostOf(origin)}
				if whole {
					facts = append(facts, "whole key", name, "whole value", text)
				}
				out = append(out, event(at, debuglog.Storage, s.which+" set "+debuglog.Text(origin, name), facts...))
			}
			return rows.Err()
		}())
	}
	return out, err
}

// hostOf is the host of a storage key: an origin, with what it is embedded in if
// that is another site.
func hostOf(key string) string {
	origin, _, _ := strings.Cut(key, "^")
	if u, err := url.Parse(origin); err == nil {
		return cmp.Or(u.Host, key)
	}
	return key
}

// unpacked is a value as it was before Chromium compressed it.
func unpacked(how int, b []byte) ([]byte, error) {
	switch how {
	case 0:
		return b, nil
	case 1:
		d, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		defer d.Close()
		return d.DecodeAll(b, nil)
	case 2:
		return snappy.Decode(nil, b)
	}
	return nil, fmt.Errorf("a compression that isn't known: %d", how)
}

func fromUTF16(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// fromLocal is a string of local storage: its first byte says how it is written.
func fromLocal(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if b[0] == 0 {
		return fromUTF16(b[1:])
	}
	r := make([]rune, 0, len(b)-1)
	for _, c := range b[1:] {
		r = append(r, rune(c))
	}
	return string(r)
}

// atTheEnd leaves of what was stored the last state of each key.
func atTheEnd(l []debuglog.Event) []debuglog.Event {
	last := map[string]int{} // the event that a key's state is from
	for i, e := range l {
		if e.What != debuglog.Storage {
			continue
		}
		which, rest, _ := strings.Cut(e.Where, " ")
		what, key, _ := strings.Cut(rest, " ")
		area := which + " " + e.Facts["of"] + " "
		switch what {
		case "set":
			last[area+key] = i
		case "remove":
			delete(last, area+key)
		case "clear":
			maps.DeleteFunc(last, func(k string, _ int) bool { return strings.HasPrefix(k, area) })
		}
	}
	keep := slices.Collect(maps.Values(last))
	var out []debuglog.Event
	for i, e := range l {
		if e.What != debuglog.Storage || slices.Contains(keep, i) {
			out = append(out, e)
		}
	}
	return out
}

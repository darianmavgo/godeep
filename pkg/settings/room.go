package settings

import (
	"context"
	"strings"

	"github.com/ncruces/go-sqlite3"
)

// maxFATFile is what godeep.db may grow to on FAT, whose files end at 4 GiB.
const maxFATFile = 4<<30 - 64<<20

// Room is the bytes of the volume that godeep.db is on, and how many godeep.db
// can still take: what is free there, and in the file itself.
func (s *Store) Room(ctx context.Context) (total, left int64, err error) {
	total, left, err = s.Space()
	if err != nil {
		return 0, 0, err
	}
	var pages, unused, size int64
	err = s.tx(ctx, false, func(db *sqlite3.Conn) error {
		for of, to := range map[string]*int64{"page_count": &pages, "freelist_count": &unused, "page_size": &size} {
			if err := eachRow(db, "PRAGMA "+of, func(st *sqlite3.Stmt) { *to = st.ColumnInt64(0) }); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil && err != errNoDB {
		return 0, 0, err
	}
	left += unused * size
	if strings.HasPrefix(s.vol.Type(), "FAT") {
		left = min(left, maxFATFile-(pages-unused)*size)
	}
	return total, left, nil
}

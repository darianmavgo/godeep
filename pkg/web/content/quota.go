package content

import (
	"context"
	"strconv"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// How much sites may keep: storage/browser/quota/quota_settings.cc.

const (
	quotaAge  = time.Minute // refresh_interval
	spareMost = 1 << 30     // kMustRemainAvailableBytes
)

// siteQuota is what one site may have of a disk: 75 % of the 80 % for all.
func siteQuota(total int64) int64 { return total / 10 * 8 / 4 * 3 }

// diskRoom is what the store's disk has room for, looked up once a minute.
type diskRoom struct {
	mu          sync.Mutex
	at          time.Time
	total, left int64 // total is 0 where it isn't known
}

func (d *diskRoom) look(ctx context.Context, st *settings.Store) {
	if !d.at.IsZero() && time.Since(d.at) < quotaAge {
		return
	}
	d.at, d.total, d.left = time.Now(), 0, 0
	if st == nil {
		return
	}
	if total, left, err := st.Room(ctx); err == nil && total > 0 {
		d.total, d.left = total, left-min(spareMost, total/100)
	}
}

// quota is what a site may keep: value, a number of MB, if it is one and less
// than the disk allows. Where the disk isn't known it is unknown.
func (d *diskRoom) quota(ctx context.Context, st *settings.Store, value string, unknown int64) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.look(ctx, st)
	most := unknown
	if d.total > 0 {
		most = siteQuota(d.total)
	}
	if n, err := strconv.ParseInt(value, 10, 32); err == nil && n >= 0 {
		most = min(most, n<<20)
	}
	return most
}

// take takes n bytes of the disk, or gives back -n.
func (d *diskRoom) take(ctx context.Context, st *settings.Store, n int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.look(ctx, st)
	if d.total > 0 && n > 0 && n > d.left {
		return false
	}
	d.left -= n
	return true
}

// known reports whether the size of the disk was known at the last look.
func (d *diskRoom) known() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.total > 0
}

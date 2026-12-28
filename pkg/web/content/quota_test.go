package content

import (
	"encoding/base64"
	"strings"
	"testing"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

func TestSiteQuota(t *testing.T) {
	const gb = 1 << 30
	for disk, want := range map[int64]int64{0: 0, 10 * gb: 6 * gb, 1000 * gb: 600 * gb} {
		if got := siteQuota(disk); got < want-10 || got > want {
			t.Errorf("of %d GB: %d, want %d", disk/gb, got, want)
		}
	}
}

// This computer's own disk: a file is taken only if there is room for it.
func TestRoomOfTheDisk(t *testing.T) {
	vol, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vol.Close()
	st := settings.Open(vol)
	if err := st.WebHistoryPut(t.Context(), "https://a.test/", "a"); err != nil {
		t.Fatal(err)
	}
	total, left, err := st.Room(t.Context())
	if err != nil || total <= 0 || left <= 0 || left > total {
		t.Fatalf("room: %d of %d, %v", left, total, err)
	}
	var d diskRoom
	if got := d.quota(t.Context(), st, "", "the quota", 5); got != siteQuota(total) {
		t.Errorf("the quota is %d of %d", got, total)
	}
	if got := d.quota(t.Context(), st, "", "7", 5); got != 7<<20 {
		t.Errorf("a lower limit: %d", got)
	}
	if d.take(t.Context(), st, left) {
		t.Error("what has to stay free was taken")
	}
	if !d.take(t.Context(), st, 1<<20) {
		t.Skip("this disk is full")
	}
	room := d.left
	if d.take(t.Context(), st, room+1) || !d.take(t.Context(), st, room) || d.take(t.Context(), st, 1) {
		t.Error("what was taken before doesn't count")
	}
	if d.take(t.Context(), st, -10); !d.take(t.Context(), st, 10) {
		t.Error("what was given back can't be taken")
	}
}

// limits.site_files_megabytes and limits.cache_storage_megabytes.
func TestRowsOfSiteStorage(t *testing.T) {
	for _, c := range []struct {
		value string
		full  bool
	}{{"1", true}, {"3", false}, {"the quota", false}} {
		vol, err := hostdir.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		st := settings.Open(vol)
		f := fetch.New()
		f.SetMode(mode.Chromium().With("limits.site_files_megabytes", c.value).With("limits.cache_storage_megabytes", c.value))
		p := &Page{origin: "https://a.test", store: st, ctx: t.Context(), fetcher: f}
		data := base64.StdEncoding.EncodeToString(make([]byte, 2<<20))
		p.filesHost([]any{"get", "f", false, true})
		l := p.filesHost([]any{"lock", "f", "readwrite"})
		got := p.filesHost([]any{"put", "f", l, 0.0, data})
		if full := got == "!"+errFilesFull.Error(); full != c.full {
			t.Errorf("files, %s MB: %v", c.value, got)
		}
		h := p.swHub()
		h.mu.Lock()
		h.open(t.Context(), st, p.origin)
		if room := h.room(p, 2<<20); room == c.full {
			t.Errorf("caches, %s MB: room %v", c.value, room)
		}
		other := &Page{origin: "https://b.test", store: st, ctx: t.Context(), fetcher: f}
		if !h.room(other, 1<<19) {
			t.Errorf("caches, %s MB: no room for another site", c.value)
		}
		if h.unsaved = maxCaches; h.room(p, 1) {
			t.Error("more in memory than the most")
		}
		h.unsaved = 0
		h.mu.Unlock()
		h.files.leave(p)
		_ = vol.Close()
		f.Close()
	}
	if !strings.HasPrefix(errFilesFull.Error(), "QuotaExceededError:") {
		t.Error(errFilesFull)
	}
}

package gomium

import (
	"math/rand/v2"

	"godeep/board/computer"
	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// memoryVolume holds a store that is never written to a disk. Pages see its
// Space as that of their disk.
type memoryVolume struct{ *memfs.FS }

// Space is such that a site may have a third of all, as in
// storage::GetIncognitoQuotaSettings; content takes 60 % of a disk for a site.
func (v memoryVolume) Space() (total, free int64, err error) {
	return v.Limit / 9 * 5, max(0, v.Limit-v.Used()), nil
}

// MemoryStore is a store for an incognito profile. All its pages together may
// have 15 to 20 % of the computer's memory, so that a page can't tell by the
// size (kIncognitoQuotaRatioLowerBound and UpperBound).
func MemoryStore() *settings.Store {
	vol := memfs.New("Incognito")
	if all := computer.Memory(); all > 0 {
		vol.Limit = int64(float64(all) * (0.15 + 0.05*rand.Float64()))
	}
	return settings.Open(memoryVolume{vol})
}

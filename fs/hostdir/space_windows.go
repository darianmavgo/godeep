package hostdir

import "golang.org/x/sys/windows"

// Space is the bytes of the disk that the directory is on, and how many of
// them this user can still take.
func (h *Dir) Space() (total, free int64, err error) {
	p, err := windows.UTF16PtrFromString(h.root.Name())
	if err != nil {
		return 0, 0, err
	}
	var mine, all, unused uint64
	if err := windows.GetDiskFreeSpaceEx(p, &mine, &all, &unused); err != nil {
		return 0, 0, err
	}
	return int64(all), int64(mine), nil
}

//go:build !godeep && !windows && !darwin && !linux

package computer

func memory() uint64 { return 0 }

func systemVersion() string { return "" }

func systemColor(string) (uint32, bool) { return 0, false }

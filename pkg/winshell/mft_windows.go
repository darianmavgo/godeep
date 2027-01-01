//go:build windows && !godeep

package winshell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	procSetFileInformationByHandle = kernel32.NewProc("SetFileInformationByHandle")
)

const (
	fileIoPriorityHintInfo = 12
	ioPriorityHintVeryLow  = 0
)

type fileIoPriorityHint struct {
	PriorityHint uint32
	_            uint32 // 8-byte alignment required by Win32 SetFileInformationByHandle
}

// setVeryLowIOPriority marks handle with IoPriorityHintVeryLow so background
// MFT/directory scans never stall foreground apps or HDD I/O.
func setVeryLowIOPriority(h windows.Handle) {
	hint := fileIoPriorityHint{PriorityHint: ioPriorityHintVeryLow}
	procSetFileInformationByHandle.Call(
		uintptr(h),
		fileIoPriorityHintInfo,
		uintptr(unsafe.Pointer(&hint)),
		unsafe.Sizeof(hint),
	)
}

// IndexFiles indexes files under root. When root is a drive root (e.g. `C:\`)
// and the process holds volume-read privileges, it reads the raw NTFS `$MFT`
// directly at IoPriorityHintVeryLow. Otherwise it falls back cleanly to a fast
// Win32 directory walk so unelevated sessions work immediately.
func IndexFiles(ctx context.Context, root string, exclude []string, maxFiles int) ([]FileEntry, string, error) {
	if root == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			root = home
		} else {
			root = `C:\`
		}
	}
	if maxFiles <= 0 {
		maxFiles = 150000
	}

	// Attempt direct NTFS $MFT read when targeting a drive root (e.g. C: or C:\).
	clean := strings.TrimRight(root, `\/`)
	if len(clean) == 2 && clean[1] == ':' {
		if entries, err := readNTFSMFT(ctx, clean, exclude, maxFiles); err == nil && len(entries) > 0 {
			return entries, "ntfs-mft", nil
		}
	}

	entries, err := walkWin32Files(ctx, root, exclude, maxFiles)
	return entries, "win32-walk", err
}

func readNTFSMFT(ctx context.Context, drive string, exclude []string, maxFiles int) ([]FileEntry, error) {
	volPath := `\\.\` + drive
	p, err := windows.UTF16PtrFromString(volPath)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_SEQUENTIAL_SCAN,
		0,
	)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	setVeryLowIOPriority(h)

	bootBuf := make([]byte, 512)
	var read uint32
	if err := windows.ReadFile(h, bootBuf, &read, nil); err != nil || read < 512 {
		return nil, fmt.Errorf("read boot sector: %w", err)
	}
	bpb, err := ParseNTFSBootSector(bootBuf)
	if err != nil {
		return nil, err
	}

	if _, err := windows.Seek(h, int64(bpb.MFTStartOffset), 0); err != nil {
		return nil, err
	}

	// Read contiguous chunks of MFT records (1 MiB per ReadFile).
	const chunkBytes = 1 << 20
	recSize := int(bpb.MFTRecordSize)
	recsPerChunk := chunkBytes / recSize
	buf := make([]byte, recsPerChunk*recSize)

	records := make(map[uint64]MFTRecord, 65536)
	var recNum uint64
	emptyRun := 0
	for len(records) < maxFiles {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		var n uint32
		err := windows.ReadFile(h, buf, &n, nil)
		if n == 0 {
			break
		}
		count := int(n) / recSize
		foundInChunk := 0
		for i := 0; i < count; i++ {
			slice := buf[i*recSize : (i+1)*recSize]
			if rec, ok := ParseMFTRecord(slice, recNum); ok {
				records[recNum] = rec
				foundInChunk++
			}
			recNum++
		}
		if foundInChunk == 0 {
			emptyRun++
			if emptyRun >= 4 {
				break
			}
		} else {
			emptyRun = 0
		}
		if err != nil {
			break
		}
	}
	return ReconstructMFTPaths(drive, records, exclude), nil
}

func walkWin32Files(ctx context.Context, root string, exclude []string, maxFiles int) ([]FileEntry, error) {
	excl := make(map[string]bool, len(exclude))
	for _, e := range exclude {
		if t := strings.ToLower(strings.TrimSpace(e)); t != "" {
			excl[t] = true
		}
	}
	out := make([]FileEntry, 0, 4096)
	queue := []string{root}
	for len(queue) > 0 && len(out) < maxFiles {
		if ctx != nil && ctx.Err() != nil {
			return out, ctx.Err()
		}
		dir := queue[0]
		queue = queue[1:]

		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range entries {
			if len(out) >= maxFiles {
				break
			}
			name := de.Name()
			if excl[strings.ToLower(name)] {
				continue
			}
			// Never follow symlinks/reparse points during bulk walk.
			if de.Type()&os.ModeSymlink != 0 {
				continue
			}
			full := filepath.Join(dir, name)
			isDir := de.IsDir()
			var sz int64
			if !isDir {
				if info, err := de.Info(); err == nil {
					sz = info.Size()
				}
			} else {
				queue = append(queue, full)
			}
			out = append(out, FileEntry{
				Path:  full,
				Name:  name,
				Dir:   dir,
				Ext:   strings.ToLower(filepath.Ext(name)),
				Size:  sz,
				IsDir: isDir,
			})
		}
	}
	return out, nil
}

// ScanDiskUsage analyzes disk space under root using NTFS $MFT or fast walk.
func ScanDiskUsage(ctx context.Context, root string, topN int) (DiskReport, error) {
	start := time.Now()
	entries, method, err := IndexFiles(ctx, root, nil, 250000)
	if err != nil && len(entries) == 0 {
		return DiskReport{}, err
	}
	rep := AggregateDiskUsage(root, method, entries, topN)
	rep.ElapsedMs = time.Since(start).Milliseconds()
	return rep, nil
}

// ReadRecycleBin parses `$Recycle.Bin\<UserSID>\$I*` metadata files on C:\.
func ReadRecycleBin() []RecycleItem {
	tok, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return nil
	}
	defer tok.Close()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return nil
	}
	dir := filepath.Join(`C:\$Recycle.Bin`, tu.User.Sid.String())
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []RecycleItem
	for _, de := range entries {
		name := de.Name()
		if !strings.HasPrefix(name, "$I") {
			continue
		}
		full := filepath.Join(dir, name)
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if item, ok := ParseRecycleBinMeta(raw, name); ok {
			out = append(out, item)
		}
	}
	return out
}

// DiscoverInstalledApps scans Windows Start Menu shortcuts and Uninstall keys
// so the GoDeep Command Launcher finds installed apps instantly.
func DiscoverInstalledApps() []InstalledApp {
	seen := make(map[string]bool)
	var out []InstalledApp

	add := func(name, target, src string) {
		name = strings.TrimSpace(name)
		target = strings.TrimSpace(target)
		if name == "" || target == "" {
			return
		}
		key := strings.ToLower(name)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, InstalledApp{Name: name, Target: target, Source: src})
	}

	// 1. Start Menu shortcuts (.lnk) — zero elevation, exact user-visible apps.
	roots := []string{}
	if appData := os.Getenv("APPDATA"); appData != "" {
		roots = append(roots, filepath.Join(appData, `Microsoft\Windows\Start Menu\Programs`))
	}
	if progData := os.Getenv("ProgramData"); progData != "" {
		roots = append(roots, filepath.Join(progData, `Microsoft\Windows\Start Menu\Programs`))
	}
	for _, r := range roots {
		_ = filepath.WalkDir(r, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.EqualFold(filepath.Ext(d.Name()), ".lnk") {
				base := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
				low := strings.ToLower(base)
				if strings.Contains(low, "uninstall") || strings.Contains(low, "readme") {
					return nil
				}
				add(base, path, "startmenu")
			}
			return nil
		})
	}

	// 2. Installed apps via Uninstall registry (DisplayName + DisplayIcon/InstallLocation).
	uninstPaths := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}
	for _, u := range uninstPaths {
		k, err := registry.OpenKey(u.root, u.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		subs, _ := k.ReadSubKeyNames(0)
		k.Close()
		for _, sub := range subs {
			sk, err := registry.OpenKey(u.root, u.path+`\`+sub, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			name, _, _ := sk.GetStringValue("DisplayName")
			icon, _, _ := sk.GetStringValue("DisplayIcon")
			sk.Close()
			if name == "" || icon == "" {
				continue
			}
			exe := strings.Trim(strings.Split(icon, ",")[0], `" `)
			if strings.HasSuffix(strings.ToLower(exe), ".exe") {
				add(name, exe, "uninstall")
			}
		}
	}
	return out
}

// LaunchTarget opens a file, folder, shortcut (.lnk), or executable via ShellExecuteW.
func LaunchTarget(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("winshell: empty launch target")
	}
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, swShow)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW(%q) failed with code %d", target, r)
	}
	return nil
}

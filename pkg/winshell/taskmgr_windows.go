//go:build windows && !godeep

package winshell

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procSetProcessInformation   = kernel32.NewProc("SetProcessInformation")
	procSetPriorityClass        = kernel32.NewProc("SetPriorityClass")
	procGlobalMemoryStatusEx    = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemPowerStatus    = kernel32.NewProc("GetSystemPowerStatus")
	procGetLogicalDriveStringsW = kernel32.NewProc("GetLogicalDriveStringsW")
	procGetDiskFreeSpaceExW     = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInformationW   = kernel32.NewProc("GetVolumeInformationW")

	wevtapi          = windows.NewLazySystemDLL("wevtapi.dll")
	procEvtQuery     = wevtapi.NewProc("EvtQuery")
	procEvtNext      = wevtapi.NewProc("EvtNext")
	procEvtRender    = wevtapi.NewProc("EvtRender")
	procEvtClose     = wevtapi.NewProc("EvtClose")
)

type processMemoryCountersEx struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

type processPowerThrottlingState struct {
	Version     uint32
	ControlMask uint32
	StateMask   uint32
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

const (
	processPowerThrottling               = 4
	processPowerThrottlingCurrentVersion = 1
	processPowerThrottlingExecutionSpeed = 0x1

	idlePriorityClass   = 0x00000040
	normalPriorityClass = 0x00000020

	evtQueryChannelPath      = 0x1
	evtQueryReverseDirection = 0x200
	evtRenderEventXml        = 1
)

// ListProcesses enumerates live Windows host processes with RAM, threads, and CPU time.
func ListProcesses() []ProcessInfo {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil
	}

	var out []ProcessInfo
	var pathBuf [windows.MAX_PATH]uint16
	for {
		name := windows.UTF16ToString(pe.ExeFile[:])
		pi := ProcessInfo{
			PID:       pe.ProcessID,
			PPID:      pe.ParentProcessID,
			Name:      name,
			Threads:   pe.Threads,
			Protected: IsProtectedProcess(pe.ProcessID, name),
		}
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID); err == nil {
			n := uint32(len(pathBuf))
			if err := windows.QueryFullProcessImageName(h, 0, &pathBuf[0], &n); err == nil && n > 0 {
				pi.Path = windows.UTF16ToString(pathBuf[:n])
			}
			var pmc processMemoryCountersEx
			pmc.Cb = uint32(unsafe.Sizeof(pmc))
			if r, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.Cb)); r != 0 {
				pi.WorkingSetMB = float64(pmc.WorkingSetSize) / (1024 * 1024)
				pi.PrivateMB = float64(pmc.PrivateUsage) / (1024 * 1024)
			}
			var create, exit, kernel, user windows.Filetime
			if err := windows.GetProcessTimes(h, &create, &exit, &kernel, &user); err == nil {
				kns := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)
				uns := uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
				pi.CPUTimeSec = float64(kns+uns) / 1e7
			}
			_ = windows.CloseHandle(h)
		}
		out = append(out, pi)
		if err := windows.Process32Next(snap, &pe); err != nil {
			break
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].WorkingSetMB != out[j].WorkingSetMB {
			return out[i].WorkingSetMB > out[j].WorkingSetMB
		}
		return out[i].PID < out[j].PID
	})
	return out
}

// SetProcessEcoQoS applies or removes Windows 11 Efficiency Mode (EcoQoS +
// idle priority) directly via SetProcessInformation without external tools.
func SetProcessEcoQoS(pid uint32, enable bool) error {
	if pid <= 4 {
		return fmt.Errorf("winshell: refusing to throttle system pid %d", pid)
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	st := processPowerThrottlingState{
		Version:     processPowerThrottlingCurrentVersion,
		ControlMask: processPowerThrottlingExecutionSpeed,
	}
	prio := uintptr(normalPriorityClass)
	if enable {
		st.StateMask = processPowerThrottlingExecutionSpeed
		prio = uintptr(idlePriorityClass)
	}
	r, _, callErr := procSetProcessInformation.Call(
		uintptr(h),
		processPowerThrottling,
		uintptr(unsafe.Pointer(&st)),
		unsafe.Sizeof(st),
	)
	_, _, _ = procSetPriorityClass.Call(uintptr(h), prio)
	if r == 0 {
		return fmt.Errorf("SetProcessInformation EcoQoS(pid=%d): %w", pid, callErr)
	}
	return nil
}

// KillProcess terminates a non-protected Windows process directly via TerminateProcess.
func KillProcess(pid uint32) error {
	if pid <= 4 {
		return fmt.Errorf("winshell: refusing to kill system pid %d", pid)
	}
	name := processBaseName(pid)
	if IsProtectedProcess(pid, name) {
		return fmt.Errorf("winshell: %s (pid %d) is a protected system process", name, pid)
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

// QuerySystemPerf reads real RAM, battery, process count, and mounted drive usage.
func QuerySystemPerf() SystemPerf {
	perf := SystemPerf{BatteryPct: -1}

	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms))); r != 0 {
		perf.TotalRAMMB = ms.TotalPhys / (1024 * 1024)
		perf.AvailRAMMB = ms.AvailPhys / (1024 * 1024)
		perf.RAMUsedPct = int(ms.MemoryLoad)
	}

	var ps systemPowerStatus
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&ps))); r != 0 {
		perf.OnACPower = ps.ACLineStatus == 1
		perf.Charging = (ps.BatteryFlag & 8) != 0
		if ps.BatteryLifePercent <= 100 && (ps.BatteryFlag&128) == 0 {
			perf.BatteryPct = int(ps.BatteryLifePercent)
		}
	}

	if snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0); err == nil {
		var pe windows.ProcessEntry32
		pe.Size = uint32(unsafe.Sizeof(pe))
		if windows.Process32First(snap, &pe) == nil {
			for {
				perf.ProcessCount++
				if windows.Process32Next(snap, &pe) != nil {
					break
				}
			}
		}
		_ = windows.CloseHandle(snap)
	}

	var buf [256]uint16
	n, _, _ := procGetLogicalDriveStringsW.Call(uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if n > 0 && int(n) < len(buf) {
		for start := 0; start < int(n); {
			end := start
			for end < int(n) && buf[end] != 0 {
				end++
			}
			if end > start {
				root := windows.UTF16ToString(buf[start:end])
				if d, ok := statDrive(root); ok {
					perf.Drives = append(perf.Drives, d)
				}
			}
			start = end + 1
		}
	}
	return perf
}

func statDrive(root string) (DriveInfo, bool) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return DriveInfo{}, false
	}
	var avail, total, free uint64
	r, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&free)),
	)
	if r == 0 || total == 0 {
		return DriveInfo{}, false
	}
	var labelBuf [64]uint16
	var fsBuf [32]uint16
	procGetVolumeInformationW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&labelBuf[0])), uintptr(len(labelBuf)),
		0, 0, 0,
		uintptr(unsafe.Pointer(&fsBuf[0])), uintptr(len(fsBuf)),
	)
	usedPct := int(float64(total-free) * 100.0 / float64(total))
	return DriveInfo{
		Root:    root,
		Label:   windows.UTF16ToString(labelBuf[:]),
		FS:      windows.UTF16ToString(fsBuf[:]),
		TotalGB: float64(total) / (1024 * 1024 * 1024),
		FreeGB:  float64(free) / (1024 * 1024 * 1024),
		UsedPct: usedPct,
	}, true
}

// ReadStartupEntries reads Windows logon Run keys directly from HKCU and HKLM.
func ReadStartupEntries() []StartupEntry {
	const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	var out []StartupEntry
	readScope := func(root registry.Key, scope string) {
		k, err := registry.OpenKey(root, runKey, registry.QUERY_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		names, err := k.ReadValueNames(0)
		if err != nil {
			return
		}
		for _, name := range names {
			val, _, err := k.GetStringValue(name)
			if err != nil {
				continue
			}
			out = append(out, StartupEntry{
				Scope:   scope,
				Name:    name,
				Command: val,
				Enabled: true,
			})
		}
	}
	readScope(registry.CURRENT_USER, "HKCU")
	readScope(registry.LOCAL_MACHINE, "HKLM")
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// ReadBootDiagnostics reads recent Windows boot-time events (Event ID 100)
// directly via wevtapi.dll EvtQuery without spawning wevtutil.exe.
func ReadBootDiagnostics(limit int) []BootDiagnostic {
	if limit <= 0 {
		limit = 5
	}
	if err := wevtapi.Load(); err != nil {
		return nil
	}
	chPtr, _ := windows.UTF16PtrFromString("Microsoft-Windows-Diagnostics-Performance/Operational")
	qPtr, _ := windows.UTF16PtrFromString("*[System[(EventID=100)]]")
	hQuery, _, _ := procEvtQuery.Call(0, uintptr(unsafe.Pointer(chPtr)), uintptr(unsafe.Pointer(qPtr)), evtQueryChannelPath|evtQueryReverseDirection)
	if hQuery == 0 {
		return nil
	}
	defer procEvtClose.Call(hQuery)

	events := make([]uintptr, limit)
	var returned uint32
	r, _, _ := procEvtNext.Call(hQuery, uintptr(limit), uintptr(unsafe.Pointer(&events[0])), 2000, 0, uintptr(unsafe.Pointer(&returned)))
	if r == 0 || returned == 0 {
		return nil
	}

	var out []BootDiagnostic
	for i := uint32(0); i < returned; i++ {
		ev := events[i]
		if ev == 0 {
			continue
		}
		xmlText := renderEventXML(ev)
		procEvtClose.Call(ev)
		if xmlText != "" {
			out = append(out, parseBootEventXML(xmlText))
		}
	}
	return out
}

func renderEventXML(hEvent uintptr) string {
	var used, propCount uint32
	procEvtRender.Call(0, hEvent, evtRenderEventXml, 0, 0, uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&propCount)))
	if used == 0 || used > 256*1024 {
		return ""
	}
	buf := make([]uint16, used/2+2)
	r, _, _ := procEvtRender.Call(0, hEvent, evtRenderEventXml, uintptr(len(buf)*2), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&propCount)))
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

func parseBootEventXML(xml string) BootDiagnostic {
	d := BootDiagnostic{EventID: 100}
	d.Time = extractAttr(xml, "SystemTime='", "'")
	d.BootTimeMs = extractDataInt(xml, "BootTime")
	d.MainPathMs = extractDataInt(xml, "MainPathBootTime")
	d.PostBootMs = extractDataInt(xml, "BootPostBootTime")
	d.Summary = fmt.Sprintf("Total %.1fs (OS %.1fs + Desktop %.1fs)",
		float64(d.BootTimeMs)/1000.0, float64(d.MainPathMs)/1000.0, float64(d.PostBootMs)/1000.0)
	return d
}

func extractAttr(s, prefix, suffix string) string {
	i := strings.Index(s, prefix)
	if i < 0 {
		return ""
	}
	s = s[i+len(prefix):]
	if j := strings.Index(s, suffix); j >= 0 {
		return s[:j]
	}
	return ""
}

func extractDataInt(xml, name string) int {
	needle := `Name='` + name + `'>`
	i := strings.Index(xml, needle)
	if i < 0 {
		needle = `Name="` + name + `">`
		i = strings.Index(xml, needle)
		if i < 0 {
			return 0
		}
	}
	rest := xml[i+len(needle):]
	j := strings.IndexByte(rest, '<')
	if j < 0 {
		return 0
	}
	v, _ := strconv.Atoi(strings.TrimSpace(rest[:j]))
	return v
}

package machw

import (
	"context"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/dev"
	"godeep/kernel/fdt"
)

// BootInfo describes the running GoDeep OS boot for live hardware status sync.
type BootInfo struct {
	BootID     string            // unique per boot session (e.g. timestamp or boot counter) so boot_count increments at most once per boot
	Timestamp  string            // YYYY-MM-DD HH:MM (UTC or local)
	Rev        string            // kernel commit + loader versions
	NumCores   int               // active GOMAXPROCS / online cores
	AppleM1    bool              // true only on real board/applem1 bare-metal Mac boots
	DeviceTree *fdt.Node         // live parsed FDT (may be nil)
	Statuses   []dev.Status      // snapshot from dev.Manager.List()
	LastLine   map[string]string // device name → latest d.Logf line this boot
}

// SyncLive updates mac_hardware rows in db from a live GoDeep OS boot on the
// Apple M1 Pro. On non-Mac targets (Parallels, hosted) it is a no-op so host
// runs never pollute native Mac confirmation statuses.
func SyncLive(ctx context.Context, db *sqlite3.Conn, info BootInfo) (updated int, err error) {
	if !info.AppleM1 {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := EnsureSchema(db); err != nil {
		return 0, err
	}

	// Track whether this bootID already incremented boot_count for a given row.
	var lastBootID string
	if st, _, perr := db.Prepare(`SELECT value FROM mac_hardware_meta WHERE key = 'last_live_boot_id'`); perr == nil && st != nil {
		if st.Step() {
			lastBootID = st.ColumnText(0)
		}
		_ = st.Close()
	}
	newBoot := info.BootID != "" && info.BootID != lastBootID

	rows, err := QueryRows(ctx, db, Filter{})
	if err != nil {
		return 0, err
	}
	byID := make(map[string]*Row, len(rows))
	byCompatReg := make(map[string]*Row, len(rows))
	byCompat := make(map[string][]*Row)
	for i := range rows {
		r := &rows[i]
		byID[r.ID] = r
		if r.RegBase != "" {
			byCompatReg[r.Compatible+"|"+strings.ToLower(r.RegBase)] = r
		}
		byCompat[r.Compatible] = append(byCompat[r.Compatible], r)
	}

	type observation struct {
		status string
		state  string
	}
	obs := map[string]observation{}
	record := func(id, status, state string) {
		r, ok := byID[id]
		if !ok {
			return
		}
		// Never overwrite wont_build security hardware unless a real driver is ready.
		if r.DriverPolicy == PolicyWontBuildSec && status != StatusConfirmed {
			return
		}
		prev, exists := obs[id]
		if !exists || statusRank(status) > statusRank(prev.status) {
			obs[id] = observation{status: status, state: state}
		}
	}

	readyNames := map[string]bool{}
	for _, st := range info.Statuses {
		isReady := st.State == dev.Ready
		if isReady {
			readyNames[st.Name] = true
		}
		status := mapDevState(st.State)
		if isReady && powerOnly(st.Compatible) {
			status = StatusUntested
		}
		stateText := formatDevState(st)
		if line := info.LastLine[st.Name]; line != "" {
			stateText = line
		}

		// 1. Direct match by (compatible, reg[0].Base).
		matched := false
		if len(st.Reg) > 0 {
			key := st.Compatible + "|" + fmt.Sprintf("%#x", st.Reg[0].Base)
			if r, ok := byCompatReg[key]; ok {
				record(r.ID, status, stateText)
				matched = true
			}
		}
		// 2. Named aliases used by board/applem1.
		if !matched {
			for _, id := range aliasTargets(st.Name, st.Compatible) {
				record(id, status, stateText)
				matched = true
			}
		}
		// 3. Unique compatible fallback (for single-instance hardware like apple,t6000-smc).
		if !matched {
			if list := byCompat[st.Compatible]; len(list) == 1 {
				record(list[0].ID, status, stateText)
			}
		}
	}

	// Board-level / coupled hardware confirmed when the kernel & drivers are up:
	if info.NumCores > 0 {
		cpuIDs := []string{
			"/cpus/cpu@0", "/cpus/cpu@1",
			"/cpus/cpu@10100", "/cpus/cpu@10101", "/cpus/cpu@10102", "/cpus/cpu@10103",
			"/cpus/cpu@10200", "/cpus/cpu@10201", "/cpus/cpu@10202", "/cpus/cpu@10203",
		}
		for i := 0; i < info.NumCores && i < len(cpuIDs); i++ {
			record(cpuIDs[i], StatusConfirmed, fmt.Sprintf("online (%d cores active)", info.NumCores))
		}
		record("/timer", StatusConfirmed, "ARMv8 generic timer running")
		record("/soc/interrupt-controller@28e100000", StatusConfirmed, "AIC2 polled every 1ms")
		record("/soc/memory-controller@200000000", StatusConfirmed, "MCC active (16 GB LPDDR5 + SLC)")
		record("/soc/power-management@28e080000", StatusConfirmed, "PMGR active")
		record("/soc/power-management@28e580000", StatusConfirmed, "PMGR east active")
		record("/soc/power-management@292280000", StatusConfirmed, "PMGR mini active")
		for _, id := range []string{"/soc/cpufreq@210e20000", "/soc/cpufreq@211e20000", "/soc/cpufreq@212e20000"} {
			record(id, StatusConfirmed, "cluster p-states set by GoBoot")
		}
	}
	// Coupled sub-blocks (IOMMUs, mailboxes, buses) proven live when their owner driver is ready:
	if readyNames["nvme0"] {
		record("/soc/sart@393c50000", StatusConfirmed, "active for nvme0 (ANS2)")
		record("/soc/mbox@38f408000", StatusConfirmed, "RTKit active for nvme0")
	}
	if readyNames["smc"] {
		record("/soc/mbox@290408000", StatusConfirmed, "RTKit active for smc")
		record("/soc/smc@290400000/gpio", StatusConfirmed, "active via smc")
		record("/soc/smc@290400000/hwmon", StatusConfirmed, "active via smc")
		record("/soc/smc@290400000/reboot", StatusConfirmed, "active via smc")
	}
	if readyNames["rtc"] {
		record("/soc/smc@290400000/rtc", StatusConfirmed, "ready: smc-rtc")
	}
	if readyNames["dcp0"] {
		record("/soc/mbox@38bc08000", StatusConfirmed, "RTKit active for dcp0")
		record("/soc/iommu@38b304000", StatusConfirmed, "active for dcp0 display pipe")
		record("/soc/iommu@38b30c000", StatusConfirmed, "active for dcp0 coprocessor")
		record("/soc/dcp@38bc00000/panel", StatusConfirmed, "active via dcp0 IOMFB")
		record("/soc/display-subsystem", StatusConfirmed, "active via dcp0")
	}
	if readyNames["gpu0"] {
		record("/soc/mbox@406408000", StatusConfirmed, "RTKit active for gpu0 (AGX)")
	}
	if readyNames["sio"] {
		record("/soc/mbox@39bc08000", StatusConfirmed, "RTKit active for sio")
		record("/soc/iommu@39b004000", StatusConfirmed, "active for sio")
		record("/soc/iommu@39b008000", StatusConfirmed, "active for sio/admac")
	}
	if readyNames["ane0"] {
		record("/soc/iommu@285800000", StatusConfirmed, "active for ane0")
		record("/soc/iommu@285810000", StatusConfirmed, "active for ane0")
		record("/soc/iommu@285820000", StatusConfirmed, "active for ane0")
	}
	if readyNames["avd0"] {
		record("/soc/iommu@287010000", StatusConfirmed, "active for avd0")
	}
	if readyNames["scaler0"] {
		record("/soc/iommu@40b200000", StatusConfirmed, "active for scaler0")
	}
	if readyNames["prores0"] {
		record("/soc/iommu@311008000", StatusConfirmed, "active for prores0")
	}
	if readyNames["hid-transport@0"] {
		record("/soc/spi@39b10c000", StatusConfirmed, "active for internal keyboard/trackpad")
		record("/soc/pinctrl@39b028000", StatusConfirmed, "active for spi-hid")
	}
	if readyNames["kbdlight"] {
		record("/led-controller", StatusConfirmed, "active via kbdlight (fpwm)")
	}
	if readyNames["fbcon"] || readyNames["xnufb"] {
		record("/chosen/framebuffer@0", StatusConfirmed, "active boot framebuffer")
	}
	if readyNames["pcie0"] || readyNames["wlan0"] || readyNames["bt0"] || readyNames["bluetooth@0,1"] {
		record("/soc/pcie@590000000", StatusConfirmed, "PCIe root complex active")
		record("/soc/iommu@581008000", StatusConfirmed, "active for PCIe port 0 (Wi-Fi/BT)")
		record("/soc/iommu@582008000", StatusConfirmed, "active for PCIe port 1 (SD reader)")
	}
	if readyNames["usb@702280000"] {
		record("/soc/iommu@702f00000", StatusConfirmed, "active for usb-drd0")
		record("/soc/iommu@702f80000", StatusConfirmed, "active for usb-drd0")
		record("/soc/phy@703000000", StatusConfirmed, "active for usb-drd0")
	}
	if readyNames["usb@b02280000"] {
		record("/soc/iommu@b02f00000", StatusConfirmed, "active for usb-drd1")
		record("/soc/iommu@b02f80000", StatusConfirmed, "active for usb-drd1")
		record("/soc/phy@b03000000", StatusConfirmed, "active for usb-drd1")
	}
	if readyNames["usb@f02280000"] {
		record("/soc/iommu@f02f00000", StatusConfirmed, "active for usb-drd2")
		record("/soc/iommu@f02f80000", StatusConfirmed, "active for usb-drd2")
		record("/soc/phy@f03000000", StatusConfirmed, "active for usb-drd2")
	}
	if readyNames["usb-pd@38"] {
		record("/soc/i2c@39b040000/usb-pd@38/connector", StatusConfirmed, "monitored by usb-pd@38")
	}
	if readyNames["usb-pd@3f"] {
		record("/soc/i2c@39b040000/usb-pd@3f/connector", StatusConfirmed, "monitored by usb-pd@3f")
	}
	if readyNames["usb-pd@3b"] {
		record("/soc/i2c@39b040000/usb-pd@3b/connector", StatusConfirmed, "monitored by usb-pd@3b")
	}
	if readyNames["acio0"] {
		record("/soc/cio@701ac0000", StatusConfirmed, "ready: acio0")
		record("/soc/cio@701ac0000/iommu@a80000", StatusConfirmed, "bound to acio0")
		record("/soc/cio@701ac0000/nhi@f00000", StatusConfirmed, "bound to acio0")
		record("/soc/mailbox@701100000", StatusConfirmed, "bound to acio0")
	}
	if readyNames["acio1"] {
		record("/soc/cio@b01ac0000", StatusConfirmed, "ready: acio1")
		record("/soc/cio@b01ac0000/iommu@a80000", StatusConfirmed, "bound to acio1")
		record("/soc/cio@b01ac0000/nhi@f00000", StatusConfirmed, "bound to acio1")
		record("/soc/mailbox@b01100000", StatusConfirmed, "bound to acio1")
	}
	if readyNames["acio2"] {
		record("/soc/cio@f01ac0000", StatusConfirmed, "ready: acio2")
		record("/soc/cio@f01ac0000/iommu@a80000", StatusConfirmed, "bound to acio2")
		record("/soc/cio@f01ac0000/nhi@f00000", StatusConfirmed, "bound to acio2")
		record("/soc/mailbox@f01100000", StatusConfirmed, "bound to acio2")
	}
	if readyNames["mca@39b600000"] {
		record("/soc/clock-controller@28e03c000", StatusConfirmed, "active for mca")
	}

	upd, _, err := db.Prepare(`
UPDATE mac_hardware SET
	boot_status     = ?,
	confirmed_at    = CASE WHEN ? != '' THEN ? ELSE confirmed_at END,
	last_boot_at    = ?,
	last_boot_state = ?,
	last_boot_rev   = ?,
	boot_count      = boot_count + ?
WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer upd.Close()

	for id, o := range obs {
		r := byID[id]
		nextStatus := o.status
		// Keep a past confirmation when this snapshot has not reached the
		// driver yet. A driver still in starting replaces it, so a hang
		// stays visible. confirmed_at is left in place.
		if !powerOnly(r.Compatible) && r.BootStatus == StatusConfirmed && nextStatus != StatusConfirmed && nextStatus != StatusFailed && nextStatus != StatusStarting {
			nextStatus = StatusConfirmed
		}
		confAt := ""
		inc := 0
		if o.status == StatusConfirmed {
			if r.ConfirmedAt == "" {
				confAt = info.Timestamp
			}
			if newBoot || r.LastBootAt == "" {
				inc = 1
			}
		}
		if r.BootStatus == nextStatus && r.LastBootState == o.state && r.LastBootRev == info.Rev && inc == 0 {
			continue
		}
		upd.Reset()
		upd.BindText(1, nextStatus)
		upd.BindText(2, confAt)
		upd.BindText(3, confAt)
		upd.BindText(4, info.Timestamp)
		upd.BindText(5, o.state)
		upd.BindText(6, info.Rev)
		upd.BindInt(7, inc)
		upd.BindText(8, id)
		if err := upd.Exec(); err != nil {
			return updated, err
		}
		updated++
	}

	if newBoot {
		if mst, _, merr := db.Prepare(`INSERT INTO mac_hardware_meta(key, value) VALUES('last_live_boot_id', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`); merr == nil && mst != nil {
			mst.BindText(1, info.BootID)
			_ = mst.Exec()
			_ = mst.Close()
		}
	}
	return updated, nil
}

func aliasTargets(name, compat string) []string {
	switch name {
	case "nvme0":
		return []string{"/soc/nvme@393cc0000"}
	case "dcp0":
		return []string{"/soc/dcp@38bc00000"}
	case "gpu0":
		return []string{"/soc/gpu@406400000"}
	case "ane0":
		return []string{"/soc/ane@285c04000"}
	case "isp0":
		return []string{"/soc/isp@384000000"}
	case "smc":
		return []string{"/soc/smc@290400000"}
	case "rtc":
		return []string{"/soc/smc@290400000/rtc"}
	case "sio":
		return []string{"/soc/sio@39bc00000"}
	case "pcie0":
		return []string{"/soc/pcie@590000000"}
	case "kbdlight":
		return []string{"/soc/pwm@39b030000"}
	case "hid-transport@0":
		return []string{"/soc/spi@39b10c000/hid-transport@0"}
	case "acio0":
		return []string{"/soc/cio@701ac0000"}
	case "acio1":
		return []string{"/soc/cio@b01ac0000"}
	case "acio2":
		return []string{"/soc/cio@f01ac0000"}
	case "wlan0", "wifi@0,0":
		return []string{"/soc/pcie@590000000/pci@0,0/wifi@0,0"}
	case "bt0", "bluetooth@0,1":
		return []string{"/soc/pcie@590000000/pci@0,0/bluetooth@0,1"}
	case "mmc0", "mmc@0,0":
		return []string{"/soc/pcie@590000000/pci@1,0/mmc@0,0"}
	case "fbcon", "xnufb":
		return []string{"/chosen/framebuffer@0"}
	}
	switch compat {
	case "pci14e4,4433":
		return []string{"/soc/pcie@590000000/pci@0,0/wifi@0,0"}
	case "pci14e4,5f71":
		return []string{"/soc/pcie@590000000/pci@0,0/bluetooth@0,1"}
	case "pci17a0,9755":
		return []string{"/soc/pcie@590000000/pci@1,0/mmc@0,0"}
	}
	return nil
}

func mapDevState(s dev.State) string {
	switch s {
	case dev.Ready:
		return StatusConfirmed
	case dev.Failed:
		return StatusFailed
	case dev.NoDriver:
		return StatusNoDriver
	case dev.Starting:
		return StatusStarting
	default:
		return StatusUntested
	}
}

func statusRank(s string) int {
	switch s {
	case StatusConfirmed:
		return 6
	case StatusFailed:
		return 5
	case StatusStarting:
		return 4
	case StatusUntested:
		return 3
	case StatusNoDriver:
		return 2
	case StatusDisabled:
		return 1
	case StatusWontBuild:
		return 0
	default:
		return 0
	}
}

func formatDevState(st dev.Status) string {
	base := string(st.State)
	if st.Err != nil {
		return base + ": " + st.Err.Error()
	}
	if st.Service != nil {
		if info, ok := st.Service.(fmt.Stringer); ok {
			if s := strings.TrimSpace(info.String()); s != "" {
				if len(s) > 120 {
					s = s[:117] + "..."
				}
				return base + ": " + s
			}
		}
	}
	return base
}

// powerOnly reports hardware whose driver does nothing with it until it is
// used (drivers/apple/ave starts the firmware for each video): ready says
// nothing about whether it works.
func powerOnly(compatible string) bool {
	switch compatible {
	case "apple,t6000-ave":
		return true
	}
	return false
}

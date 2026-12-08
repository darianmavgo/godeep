// Package hostipc implements the framed multiplexed IPC protocol between a
// host native UI process (such as GoDeepUI.exe on Windows 11) and a running
// godeep kernel over any net.Listener / net.Conn (e.g. a Windows Named Pipe).
package hostipc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// MaxFrameSize bounds a single IPC frame payload (16 MiB).
const MaxFrameSize = 16 << 20

// FrameKind identifies the role of a frame on a stream.
type FrameKind byte

const (
	FrameRequest  FrameKind = 1 // JSON RequestHeader (client -> server)
	FrameResponse FrameKind = 2 // JSON ResponseHeader (server -> client)
	FrameData     FrameKind = 3 // Raw stream bytes or JSON event line (bidirectional)
	FrameResize   FrameKind = 4 // JSON ResizePayload for interactive TTY streams (client -> server)
	FrameCancel   FrameKind = 5 // Cooperative cancellation of StreamID's context (client -> server)
	FrameClose    FrameKind = 6 // Half-close / EOF of stream input (bidirectional)
)

const frameHeaderLen = 9

// Frame is one multiplexed wire message: [uint32be Length][uint32be StreamID][uint8 Kind][Payload].
type Frame struct {
	StreamID uint32
	Kind     FrameKind
	Payload  []byte
}

// WriteFrame writes f to w atomically if w serializes writes (see frameWriter).
func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Payload) > MaxFrameSize {
		return fmt.Errorf("hostipc: payload %d exceeds max %d", len(f.Payload), MaxFrameSize)
	}
	var hdr [frameHeaderLen]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(f.Payload)))
	binary.BigEndian.PutUint32(hdr[4:8], f.StreamID)
	hdr[8] = byte(f.Kind)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(f.Payload) > 0 {
		if _, err := w.Write(f.Payload); err != nil {
			return err
		}
	}
	return nil
}

// ReadFrame reads the next frame from r.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [frameHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(hdr[0:4])
	if length > MaxFrameSize {
		return Frame{}, fmt.Errorf("hostipc: frame length %d exceeds max %d", length, MaxFrameSize)
	}
	f := Frame{
		StreamID: binary.BigEndian.Uint32(hdr[4:8]),
		Kind:     FrameKind(hdr[8]),
	}
	if length > 0 {
		f.Payload = make([]byte, length)
		if _, err := io.ReadFull(r, f.Payload); err != nil {
			return Frame{}, err
		}
	}
	return f, nil
}

// RequestHeader is the JSON payload of a FrameRequest.
type RequestHeader struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// ResponseHeader is the JSON payload of a FrameResponse.
type ResponseHeader struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// ResizePayload is the JSON payload of a FrameResize.
type ResizePayload struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// --- Strongly-typed DTOs shared with the C# Native UI ---

type PingResult struct {
	Version     string `json:"version"`
	GOOS        string `json:"goos"`
	GOARCH      string `json:"goarch"`
	GoVersion   string `json:"go_version"`
	GOMAXPROCS  int    `json:"gomaxprocs"`
	HostPID     int    `json:"host_pid"`
	BootUnixMs  int64  `json:"boot_unix_ms"`
	UptimeMs    int64  `json:"uptime_ms"`
	UIConnected bool   `json:"ui_connected"`
}

type CommandItem struct {
	Name     string `json:"name"`
	Usage    string `json:"usage"`
	Kind     string `json:"kind"`     // "builtin" or "program"
	Category string `json:"category"` // e.g. "System & Processes", "Filesystems", "Network", "Tools"
}

type FeatureInfo struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Help  string `json:"help"`
}

type VolumeInfo struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Label    string `json:"label"`
	Writable bool   `json:"writable"`
}

type PortInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Calls   int64  `json:"calls"`
	Servers int    `json:"servers"`
}

type DeviceInfo struct {
	Name       string `json:"name"`
	Compatible string `json:"compatible"`
	State      string `json:"state"`
	PID        int    `json:"pid"`
	Restarts   int    `json:"restarts"`
}

type CatalogResult struct {
	Version  string        `json:"version"`
	Board    string        `json:"board"`
	Commands []CommandItem `json:"commands"`
	Features []FeatureInfo `json:"features"`
	Volumes  []VolumeInfo  `json:"volumes"`
	Ports    []PortInfo    `json:"ports"`
	Devices  []DeviceInfo  `json:"devices"`
}

type ExecParams struct {
	Cmd string `json:"cmd"`
	Cwd string `json:"cwd,omitempty"`
}

type ExecResult struct {
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	ErrorText  string `json:"error_text,omitempty"`
}

type TTYOpenParams struct {
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	Cwd  string `json:"cwd,omitempty"`
	Echo bool   `json:"echo"`
}

type TTYOpenResult struct {
	PID int `json:"pid"`
}

type CompleteParams struct {
	Line string `json:"line"`
	Cwd  string `json:"cwd,omitempty"`
}

type CompleteResult struct {
	Start      int      `json:"start"`
	Candidates []string `json:"candidates"`
}

type ProcInfo struct {
	PID             string `json:"pid"`
	NumericPID      int    `json:"numeric_pid"`
	PPID            string `json:"ppid"`
	Name            string `json:"name"`
	State           string `json:"state"`
	Uptime          string `json:"uptime"`
	Goroutines      int    `json:"goroutines"`
	GoroutineStates string `json:"goroutine_states"`
	Killable        bool   `json:"killable"`
}

type GoroutineInfo struct {
	GID      int    `json:"gid"`
	PID      int    `json:"pid"`
	Proc     string `json:"proc"`
	State    string `json:"state"`
	Waiting  string `json:"waiting"`
	Function string `json:"function"`
	Locked   bool   `json:"locked"`
}

type KillParams struct {
	PID int `json:"pid"`
}

type VFSPathParams struct {
	Path string `json:"path"` // VOLUME:PATH or /VOLUME/PATH
}

type VFSEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime string `json:"mod_time"`
}

type VFSReadResult struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
	IsBinary  bool   `json:"is_binary"`
	Text      string `json:"text"`
	Writable  bool   `json:"writable"`
}

type VFSWriteParams struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

type SQLTablesParams struct {
	DBPath string `json:"db_path"` // default GODEEPDATA:godeep/godeep.db
}

type SQLColumnInfo struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	NotNull    bool   `json:"not_null"`
	PrimaryKey bool   `json:"primary_key"`
}

type SQLTableInfo struct {
	Name    string          `json:"name"`
	Kind    string          `json:"kind"` // "table" or "view"
	Columns []SQLColumnInfo `json:"columns"`
}

type SQLQueryParams struct {
	DBPath string `json:"db_path"`
	SQL    string `json:"sql"`
	Limit  int    `json:"limit,omitempty"`
}

type SQLQueryResult struct {
	Columns   []string   `json:"columns"`
	Rows      [][]string `json:"rows"`
	RowCount  int        `json:"row_count"`
	Truncated bool       `json:"truncated"`
	ElapsedMs int64      `json:"elapsed_ms"`
}

type FocusStatusResult struct {
	Active       bool     `json:"active"`
	EndsAt       string   `json:"ends_at,omitempty"`
	RemainingSec int64    `json:"remaining_sec"`
	BlockedHosts []string `json:"blocked_hosts"`
	AllowedHosts []string `json:"allowed_hosts"`
	HostNote     string   `json:"host_note,omitempty"`
	SyncNote     string   `json:"sync_note,omitempty"`
	// After focus.action block/unblock/allow/unallow: the sites it changed
	// (as stored: https://www.cnn.com/x -> www.cnn.com) and the ones it
	// refused, each "site: reason".
	Changed  []string `json:"changed,omitempty"`
	Rejected []string `json:"rejected,omitempty"`
	// Hosted only: whether the system hosts file already matches the
	// policy. False means system browsers aren't blocked (or unblocked)
	// yet: an app that can ask for an administrator applies focus.hosts.
	HostsInSync *bool `json:"hosts_in_sync,omitempty"`
}

// FocusHostsResult (focus.hosts) is what the system hosts file should
// hold. The daemon can't raise a password or Touch ID prompt; the desktop
// app checks that Content differs from the file only in godeep's section
// and writes it as an administrator.
type FocusHostsResult struct {
	Path    string   `json:"path"`
	Content string   `json:"content"`
	InSync  bool     `json:"in_sync"`
	Names   []string `json:"names"`
	// Cleared is the file without godeep's section, for the end of the block.
	Cleared string `json:"cleared,omitempty"`
	// macOS and Windows: the firewall half of the block (apps/focus firewall.go).
	// Firewall is the addresses pf / Windows Defender Firewall refuses, resolved now;
	// FirewallExempt the names left to the hosts file; EndsAt when the block ends
	// (RFC 3339), for the app's end-of-block cleanup.
	Firewall       []string `json:"firewall,omitempty"`
	FirewallExempt []string `json:"firewall_exempt,omitempty"`
	EndsAt         string   `json:"ends_at,omitempty"`
}

// SSHForwardPort is where another computer reaches this service through
// godeep's sshd: `ssh -N -L 127.0.0.1:5643:localhost:5643 root@HOST`, then
// connect to 127.0.0.1:5643 (or forward a Unix socket: -L /tmp/g.sock:…).
// sshd hands the forward to the service in-process; nothing listens on 5643.
const SSHForwardPort = 5643

type FocusActionParams struct {
	Action string   `json:"action"`          // "block", "unblock", "allow", "unallow", "start", "stop"
	Hosts  []string `json:"hosts,omitempty"` // each may list several sites: "cnn.com, foxnews.com"
	Spec   string   `json:"spec,omitempty"`  // duration or "until HH:MM"
}

type SettingsItemDTO struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	Updated   string `json:"updated"`
}

type SettingsMutateParams struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Value     string `json:"value,omitempty"`
}

type TelemetrySnapshot struct {
	UptimeMs       int64   `json:"uptime_ms"`
	GOMAXPROCS     int     `json:"gomaxprocs"`
	Goroutines     uint64  `json:"goroutines"`
	ProcCount      int     `json:"proc_count"`
	HeapBytes      uint64  `json:"heap_bytes"`
	TotalBytes     uint64  `json:"total_bytes"`
	GCCycles       uint64  `json:"gc_cycles"`
	UserCPUSeconds float64 `json:"user_cpu_seconds"`
	FocusActive    bool    `json:"focus_active"`
	GoSharePending int     `json:"goshare_pending,omitempty"`
	GoSharePeers   int     `json:"goshare_peers,omitempty"`
}

type UIEvent struct {
	Event string `json:"event"`          // "activate", "open_page"
	Page  string `json:"page,omitempty"` // "hub", "shell", "procs", "files", "sql", "focus", "logs"
}

var ErrClosed = errors.New("hostipc: connection closed")

// UITargetParams asks for one target's column of the ui_targets table
// (pkg/uitarget). Target is "<goos>_<goarch>"; empty means the daemon's own.
type UITargetParams struct {
	Target string `json:"target,omitempty"`
}

// UITargetResult is that column: field -> value.
type UITargetResult struct {
	Target string            `json:"target"`
	Fields map[string]string `json:"fields"`
}

// --- GoShare (over GoOutside) DTOs ---

type GoShareFileDTO struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	MIME string `json:"mime,omitempty"`
}

type GoSharePeerDTO struct {
	ID           string `json:"id"`
	PubKey       string `json:"pub_key,omitempty"`
	Name         string `json:"name"`
	OS           string `json:"os"`
	Addr         string `json:"addr"`
	Port         int    `json:"port"`
	Transport    string `json:"transport"`
	TailscaleDNS string `json:"tailscale_dns,omitempty"`
	OnTailnet    bool   `json:"on_tailnet"`
	SameUser     bool   `json:"same_user"`
	Online       bool   `json:"online"`
	Trusted      bool   `json:"trusted"`
	LastSeen     string `json:"last_seen"`
}

type GoShareTrustedDTO struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	PubKey        string `json:"pub_key"`
	TailscaleNode string `json:"tailscale_node,omitempty"`
	AddedAt       string `json:"added_at"`
}

type GoShareTransferDTO struct {
	ID         string           `json:"id"`
	Direction  string           `json:"direction"`
	PeerID     string           `json:"peer_id"`
	PeerName   string           `json:"peer_name"`
	PeerOS     string           `json:"peer_os,omitempty"`
	PeerAddr   string           `json:"peer_addr,omitempty"`
	Transport  string           `json:"transport,omitempty"`
	Files      []GoShareFileDTO `json:"files"`
	SavedPaths []string         `json:"saved_paths"`
	TotalBytes int64            `json:"total_bytes"`
	DoneBytes  int64            `json:"done_bytes"`
	State      string           `json:"state"`
	Error      string           `json:"error,omitempty"`
	CreatedAt  string           `json:"created_at"`
	UpdatedAt  string           `json:"updated_at"`
	Trusted    bool             `json:"trusted"`
}

type GoShareStatusResult struct {
	ID                 string               `json:"id"`
	PubKey             string               `json:"pub_key"`
	Name               string               `json:"name"`
	OS                 string               `json:"os"`
	ListenAddr         string               `json:"listen_addr"`
	ListenPort         int                  `json:"listen_port"`
	HTTPPort           int                  `json:"http_port,omitempty"`
	Inbox              string               `json:"inbox"`
	InboxHostPath      string               `json:"inbox_host_path,omitempty"`
	AutoTrustTailscale bool                 `json:"auto_trust_tailscale"`
	TailscaleRunning   bool                 `json:"tailscale_running"`
	TailscaleIP        string               `json:"tailscale_ip,omitempty"`
	TailscaleDNS       string               `json:"tailscale_dns,omitempty"`
	Transports         []string             `json:"transports"`
	Peers              []GoSharePeerDTO     `json:"peers"`
	Trusted            []GoShareTrustedDTO  `json:"trusted"`
	Transfers          []GoShareTransferDTO `json:"transfers"`
	PendingCount       int                  `json:"pending_count"`
}

type GoShareSendParams struct {
	Target string   `json:"target"`
	Paths  []string `json:"paths"`
}

type GoShareRespondParams struct {
	TransferID string `json:"transfer_id"`
	Accept     bool   `json:"accept"`
	Trust      bool   `json:"trust"`
}

type GoShareUntrustParams struct {
	ID string `json:"id"`
}

type GoShareConfigParams struct {
	DeviceName         string `json:"device_name,omitempty"`
	Inbox              string `json:"inbox,omitempty"`
	AutoTrustTailscale *bool  `json:"auto_trust_tailscale,omitempty"`
}

type GoShareEventDTO struct {
	Kind     string              `json:"kind"`
	Transfer *GoShareTransferDTO `json:"transfer,omitempty"`
	Peer     *GoSharePeerDTO     `json:"peer,omitempty"`
}

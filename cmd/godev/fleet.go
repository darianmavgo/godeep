package godev

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/hostdir"
	"godeep/internal/progress"
)

func init() {
	addArgs("fleet", "live multi-agent dashboard across Mac and Win11: fleet [--addr :5649] [--peer http://HOST:5649]... [--cli]", fleetCmd)
}

// FleetWorktree describes one git worktree on a machine.
type FleetWorktree struct {
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Branch      string   `json:"branch"`
	Head        string   `json:"head"`
	Agent       string   `json:"agent"`
	DirtyCount  int      `json:"dirty_count"`
	DiffStat    string   `json:"diff_stat,omitempty"`
	DirtyFiles  []string `json:"dirty_files,omitempty"`
	LastSubject string   `json:"last_subject"`
	LastAge     string   `json:"last_age"`
}

// FleetAgentActivity describes a live or recently active Antigravity or Claude
// agent session discovered on this machine.
type FleetAgentActivity struct {
	Agent      string `json:"agent"` // "gemini" or "claude"
	ID         string `json:"id"`
	Status     string `json:"status"` // "working" (<45s) or "idle"
	UpdatedAgo string `json:"updated_ago"`
	UpdatedAt  int64  `json:"updated_at"`
	Summary    string `json:"summary"`
}

// FleetProc describes a live build, test, or CLI agent process on this machine.
type FleetProc struct {
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	Agent   string `json:"agent"`
	Command string `json:"command"`
}

// FleetCommit describes one recent git commit across all refs.
type FleetCommit struct {
	Hash      string `json:"hash"`
	Refs      string `json:"refs,omitempty"`
	Subject   string `json:"subject"`
	Author    string `json:"author"`
	Agent     string `json:"agent"`
	Age       string `json:"age"`
	Timestamp int64  `json:"timestamp"`
}

// FleetProgressEvent is a recent row from docs/progress.db's events table.
type FleetProgressEvent struct {
	ID         int    `json:"id"`
	At         string `json:"at"`
	Agent      string `json:"agent"`
	Driver     string `json:"driver"`
	Capability string `json:"capability"`
	Field      string `json:"field"`
	Value      string `json:"value"`
	Pending    bool   `json:"pending"`
}

// FleetPlatformGap is an unclosed daily-driver parity gap from platform_gaps.
type FleetPlatformGap struct {
	Area       string `json:"area"`
	Capability string `json:"capability"`
	GoDeep     string `json:"godeep"`
	Notes      string `json:"notes"`
}

// FleetProgress summarizes docs/progress.db.
type FleetProgress struct {
	TotalCaps      int                  `json:"total_caps"`
	NativeCaps     int                  `json:"native_caps"`
	ParallelsCaps  int                  `json:"parallels_caps"`
	InProgressCaps int                  `json:"in_progress_caps"`
	PendingEvents  int                  `json:"pending_events"`
	RecentEvents   []FleetProgressEvent `json:"recent_events,omitempty"`
	PlatformGaps   []FleetPlatformGap   `json:"platform_gaps,omitempty"`
}

// FleetNodeSnapshot is the live state of a single machine (Win11 or Mac).
type FleetNodeSnapshot struct {
	Host      string               `json:"host"`
	OS        string               `json:"os"`
	Arch      string               `json:"arch"`
	RepoRoot  string               `json:"repo_root"`
	Now       time.Time            `json:"now"`
	PeerURL   string               `json:"peer_url,omitempty"`
	Online    bool                 `json:"online"`
	Error     string               `json:"error,omitempty"`
	Agents    []FleetAgentActivity `json:"agents"`
	Procs     []FleetProc          `json:"procs"`
	Worktrees []FleetWorktree      `json:"worktrees"`
	Leases    []LeaseInfo          `json:"leases"`
	Commits   []FleetCommit        `json:"commits"`
	Progress  *FleetProgress       `json:"progress,omitempty"`
}

// FleetSnapshot aggregates the local machine and all configured peer machines.
type FleetSnapshot struct {
	GeneratedAt time.Time           `json:"generated_at"`
	Nodes       []FleetNodeSnapshot `json:"nodes"`
}

type fleetFlags struct {
	addr  string
	peers []string
	cli   bool
}

func parseFleetArgs(args []string) (fleetFlags, error) {
	f := fleetFlags{addr: "127.0.0.1:5649"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "status" || a == "--cli" {
			f.cli = true
			continue
		}
		if !strings.HasPrefix(a, "--") {
			return f, fmt.Errorf("fleet: unexpected argument %q", a)
		}
		name, val, ok := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !ok {
			if i+1 >= len(args) {
				return f, fmt.Errorf("fleet: %s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "addr":
			f.addr = val
		case "peer":
			for _, p := range strings.Split(val, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				if !strings.HasPrefix(p, "http://") && !strings.HasPrefix(p, "https://") {
					p = "http://" + p
				}
				f.peers = append(f.peers, strings.TrimRight(p, "/"))
			}
		default:
			return f, fmt.Errorf("fleet: unknown flag --%s", name)
		}
	}
	return f, nil
}

func fleetCmd(r *Run, args []string) error {
	f, err := parseFleetArgs(args)
	if err != nil {
		return err
	}
	if f.cli {
		snap := collectFleetSnapshot(r.ctx, r.root, f.peers)
		printFleetCLI(os.Stdout, snap)
		return nil
	}

	mux := newFleetMux(r.root, f.peers)
	ln, err := net.Listen("tcp", f.addr)
	if err != nil {
		return fmt.Errorf("fleet: listen %s: %w", f.addr, err)
	}
	srv := &http.Server{Handler: mux}
	go func() {
		<-r.ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	fmt.Printf("godev fleet dashboard listening on http://127.0.0.1:%d (bound %s)\n", ln.Addr().(*net.TCPAddr).Port, f.addr)
	if len(f.peers) > 0 {
		fmt.Printf("  federated peers: %s\n", strings.Join(f.peers, ", "))
	}
	fmt.Println("  press Ctrl-C to stop")
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func newFleetMux(repoRoot string, peers []string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, fleetDashboardHTML)
	})
	mux.HandleFunc("/api/node", func(w http.ResponseWriter, r *http.Request) {
		snap := collectNodeSnapshot(r.Context(), repoRoot)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(snap)
	})
	mux.HandleFunc("/api/fleet", func(w http.ResponseWriter, r *http.Request) {
		snap := collectFleetSnapshot(r.Context(), repoRoot, peers)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_ = json.NewEncoder(w).Encode(snap)
	})
	mux.HandleFunc("/api/fetch", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cmd := exec.CommandContext(r.Context(), "git", "-C", repoRoot, "fetch", "--all", "--prune")
		out, err := cmd.CombinedOutput()
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error(), "output": string(out)})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "output": string(out)})
	})
	return mux
}

func collectFleetSnapshot(ctx context.Context, repoRoot string, peers []string) FleetSnapshot {
	nodes := make([]FleetNodeSnapshot, 1+len(peers))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		nodes[0] = collectNodeSnapshot(ctx, repoRoot)
	}()

	for i, peer := range peers {
		wg.Add(1)
		go func(idx int, baseURL string) {
			defer wg.Done()
			nodes[idx] = fetchPeerNode(ctx, peerClient, baseURL)
		}(i+1, peer)
	}
	wg.Wait()
	return FleetSnapshot{
		GeneratedAt: time.Now().UTC(),
		Nodes:       nodes,
	}
}

const (
	peerConnectTimeout = 3 * time.Second
	peerTimeout        = 20 * time.Second
)

// peerClient is shared, so that its idle connections are reused.
var peerClient = newPeerClient()

// newPeerClient has two limits: a peer that is off is given up on quickly,
// but one that answers slowly because it is busy is not reported offline.
func newPeerClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: peerConnectTimeout}).DialContext
	return &http.Client{Transport: tr, Timeout: peerTimeout}
}

func fetchPeerNode(ctx context.Context, client *http.Client, baseURL string) FleetNodeSnapshot {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/node", nil)
	if err != nil {
		return FleetNodeSnapshot{Host: baseURL, PeerURL: baseURL, Online: false, Error: err.Error(), Now: time.Now().UTC()}
	}
	resp, err := client.Do(req)
	if err != nil {
		return FleetNodeSnapshot{Host: baseURL, PeerURL: baseURL, Online: false, Error: err.Error(), Now: time.Now().UTC()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return FleetNodeSnapshot{Host: baseURL, PeerURL: baseURL, Online: false, Error: resp.Status, Now: time.Now().UTC()}
	}
	var snap FleetNodeSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return FleetNodeSnapshot{Host: baseURL, PeerURL: baseURL, Online: false, Error: err.Error(), Now: time.Now().UTC()}
	}
	snap.PeerURL = baseURL
	snap.Online = true
	return snap
}

func collectNodeSnapshot(ctx context.Context, repoRoot string) FleetNodeSnapshot {
	host, _ := os.Hostname()
	snap := FleetNodeSnapshot{
		Host:     host,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		RepoRoot: repoRoot,
		Now:      time.Now().UTC(),
		Online:   true,
	}
	snap.Agents = collectLiveAgentSessions(20 * time.Minute)
	snap.Procs = collectActiveProcs(ctx)
	snap.Worktrees = collectWorktrees(ctx, repoRoot)
	if leases, err := ListLeases(""); err == nil {
		snap.Leases = leases
	}
	snap.Commits = collectRecentCommits(ctx, repoRoot, 25)
	if prog, err := collectFleetProgress(repoRoot); err == nil {
		snap.Progress = prog
	}
	return snap
}

func collectWorktrees(ctx context.Context, repoRoot string) []FleetWorktree {
	out, err := exec.CommandContext(ctx, "git", "-C", repoRoot, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return nil
	}
	var list []FleetWorktree
	var cur *FleetWorktree
	flush := func() {
		if cur == nil || cur.Path == "" {
			return
		}
		cur.Name = filepath.Base(cur.Path)
		enrichWorktree(ctx, cur)
		list = append(list, *cur)
		cur = nil
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &FleetWorktree{Path: strings.TrimPrefix(line, "worktree ")}
		case strings.HasPrefix(line, "HEAD ") && cur != nil:
			h := strings.TrimPrefix(line, "HEAD ")
			if len(h) > 8 {
				h = h[:8]
			}
			cur.Head = h
		case strings.HasPrefix(line, "branch ") && cur != nil:
			b := strings.TrimPrefix(line, "branch ")
			cur.Branch = strings.TrimPrefix(b, "refs/heads/")
		case line == "detached" && cur != nil:
			cur.Branch = "(detached)"
		}
	}
	flush()
	return list
}

func enrichWorktree(ctx context.Context, wt *FleetWorktree) {
	wt.Agent = inferAgent(wt.Branch+" "+wt.Name, "")
	if st, err := exec.CommandContext(ctx, "git", "-C", wt.Path, "status", "--porcelain").Output(); err == nil {
		for _, line := range strings.Split(string(st), "\n") {
			line = strings.TrimRight(line, "\r\n")
			if strings.TrimSpace(line) == "" {
				continue
			}
			wt.DirtyCount++
			if len(wt.DirtyFiles) < 8 {
				wt.DirtyFiles = append(wt.DirtyFiles, strings.TrimSpace(line))
			}
		}
	}
	if wt.DirtyCount > 0 {
		if ds, err := exec.CommandContext(ctx, "git", "-C", wt.Path, "diff", "--shortstat").Output(); err == nil {
			wt.DiffStat = strings.TrimSpace(string(ds))
		}
	}
	if logOut, err := exec.CommandContext(ctx, "git", "-C", wt.Path, "log", "-n", "1", "--format=%cr\x1f%s\x1f%b").Output(); err == nil {
		parts := strings.SplitN(strings.TrimSpace(string(logOut)), "\x1f", 3)
		if len(parts) >= 2 {
			wt.LastAge = parts[0]
			wt.LastSubject = parts[1]
		}
		if wt.Agent == "human" && len(parts) == 3 {
			wt.Agent = inferAgent(parts[1], parts[2])
		}
	}
}

func collectRecentCommits(ctx context.Context, repoRoot string, limit int) []FleetCommit {
	out, err := exec.CommandContext(ctx, "git", "-C", repoRoot, "log", "--all",
		fmt.Sprintf("-n%d", limit),
		"--format=%h\x1f%D\x1f%s\x1f%an\x1f%cr\x1f%ct\x1f%b\x1e").Output()
	if err != nil {
		return nil
	}
	var commits []FleetCommit
	for _, rec := range strings.Split(string(out), "\x1e") {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\x1f", 7)
		if len(parts) < 6 {
			continue
		}
		var ts int64
		_, _ = fmt.Sscan(parts[5], &ts)
		body := ""
		if len(parts) == 7 {
			body = parts[6]
		}
		commits = append(commits, FleetCommit{
			Hash:      parts[0],
			Refs:      strings.TrimSpace(parts[1]),
			Subject:   parts[2],
			Author:    parts[3],
			Age:       parts[4],
			Timestamp: ts,
			Agent:     inferAgent(parts[1]+" "+parts[2], body),
		})
	}
	sort.SliceStable(commits, func(i, j int) bool {
		return commits[i].Timestamp > commits[j].Timestamp
	})
	return commits
}

func inferAgent(header, body string) string {
	low := strings.ToLower(header + "\n" + body)
	switch {
	case strings.Contains(low, "co-authored-by: gemini") || strings.Contains(low, "(gemini)") ||
		strings.Contains(low, "agent/win11-agy") || strings.Contains(low, "agent/mac-agy") ||
		strings.Contains(low, "agent/gemini") || strings.Contains(low, "-agy-"):
		return "gemini"
	case strings.Contains(low, "co-authored-by: claude") || strings.Contains(low, "(claude)") ||
		strings.Contains(low, "agent/win11-claude") || strings.Contains(low, "agent/mac-claude") ||
		strings.Contains(low, "agent/claude") || strings.Contains(low, "-claude-"):
		return "claude"
	case strings.Contains(low, "co-authored-by: grok") || strings.Contains(low, "(grok)") ||
		strings.Contains(low, "agent/grok"):
		return "grok"
	default:
		return "human"
	}
}

func collectLiveAgentSessions(window time.Duration) []FleetAgentActivity {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	now := time.Now()
	cutoff := now.Add(-window)
	var out []FleetAgentActivity

	// 1. Antigravity (Gemini) conversations under ~/.gemini/antigravity/brain/<id>/.system_generated/logs/transcript.jsonl
	agyLogs, _ := filepath.Glob(filepath.Join(home, ".gemini", "antigravity", "brain", "*", ".system_generated", "logs", "transcript.jsonl"))
	for _, p := range agyLogs {
		fi, err := os.Stat(p)
		if err != nil || fi.ModTime().Before(cutoff) {
			continue
		}
		convID := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(p))))
		shortID := convID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		age := now.Sub(fi.ModTime())
		status := "idle"
		if age < 45*time.Second {
			status = "working"
		}
		out = append(out, FleetAgentActivity{
			Agent:      "gemini",
			ID:         shortID,
			Status:     status,
			UpdatedAgo: formatShortAge(age),
			UpdatedAt:  fi.ModTime().Unix(),
			Summary:    summarizeTranscriptTail(p),
		})
	}

	// 2. Claude Code sessions under ~/.claude/projects/*/*.jsonl
	claudeLogs, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
	for _, p := range claudeLogs {
		fi, err := os.Stat(p)
		if err != nil || fi.ModTime().Before(cutoff) {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(p), ".jsonl")
		if len(id) > 8 {
			id = id[:8]
		}
		age := now.Sub(fi.ModTime())
		status := "idle"
		if age < 45*time.Second {
			status = "working"
		}
		out = append(out, FleetAgentActivity{
			Agent:      "claude",
			ID:         id,
			Status:     status,
			UpdatedAgo: formatShortAge(age),
			UpdatedAt:  fi.ModTime().Unix(),
			Summary:    summarizeTranscriptTail(p),
		})
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt > out[j].UpdatedAt
	})
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func formatShortAge(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
}

func summarizeTranscriptTail(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "active session"
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "active session"
	}
	const maxTail = 24 * 1024
	start := fi.Size() - maxTail
	if start < 0 {
		start = 0
	}
	buf := make([]byte, fi.Size()-start)
	n, _ := f.ReadAt(buf, start)
	lines := strings.Split(strings.TrimSpace(string(buf[:n])), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if s := extractActivityHint(m); s != "" {
			if len(s) > 110 {
				s = s[:110] + "..."
			}
			return s
		}
	}
	return "active session"
}

func extractActivityHint(m map[string]any) string {
	for _, key := range []string{"focus", "toolSummary", "tool_name", "toolName", "name"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if typ, ok := m["type"].(string); ok && typ != "" {
		if msg, ok := m["message"].(map[string]any); ok {
			if content, ok := msg["content"].([]any); ok {
				for j := len(content) - 1; j >= 0; j-- {
					if blk, ok := content[j].(map[string]any); ok {
						if name, ok := blk["name"].(string); ok && name != "" {
							return "tool: " + name
						}
						if txt, ok := blk["text"].(string); ok && strings.TrimSpace(txt) != "" {
							first, _, _ := strings.Cut(strings.TrimSpace(txt), "\n")
							return first
						}
					}
				}
			}
		}
		return typ
	}
	return ""
}

func collectActiveProcs(ctx context.Context) []FleetProc {
	selfPID := os.Getpid()
	var procs []FleetProc
	if runtime.GOOS == "windows" {
		cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command",
			`Get-CimInstance Win32_Process | Where-Object { $_.Name -match '^(claude|agy|go|godeep)\.exe$' } | Select-Object ProcessId,Name,CommandLine | ConvertTo-Json -Compress`)
		out, err := cmd.Output()
		if err != nil {
			return nil
		}
		raw := strings.TrimSpace(string(out))
		if raw == "" {
			return nil
		}
		type winProc struct {
			ProcessID   int    `json:"ProcessId"`
			Name        string `json:"Name"`
			CommandLine string `json:"CommandLine"`
		}
		var list []winProc
		if strings.HasPrefix(raw, "[") {
			_ = json.Unmarshal([]byte(raw), &list)
		} else {
			var one winProc
			if json.Unmarshal([]byte(raw), &one) == nil {
				list = append(list, one)
			}
		}
		for _, p := range list {
			if p.ProcessID == selfPID || strings.Contains(strings.ToLower(p.CommandLine), "godev fleet") {
				continue
			}
			cmdStr := strings.TrimSpace(p.CommandLine)
			if len(cmdStr) > 120 {
				cmdStr = cmdStr[:120] + "..."
			}
			procs = append(procs, FleetProc{
				PID:     p.ProcessID,
				Name:    p.Name,
				Agent:   inferProcAgent(p.Name, cmdStr),
				Command: cmdStr,
			})
		}
		return procs
	}

	out, err := exec.CommandContext(ctx, "ps", "-eo", "pid=,comm=,args=").Output()
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		var pid int
		_, _ = fmt.Sscan(fields[0], &pid)
		if pid == 0 || pid == selfPID {
			continue
		}
		comm := filepath.Base(fields[1])
		cmdLine := strings.Join(fields[2:], " ")
		low := strings.ToLower(comm + " " + cmdLine)
		if strings.Contains(low, "godev fleet") {
			continue
		}
		if !(comm == "claude" || comm == "agy" || comm == "go" || comm == "godeep" || strings.Contains(low, "hwloop")) {
			continue
		}
		if len(cmdLine) > 120 {
			cmdLine = cmdLine[:120] + "..."
		}
		procs = append(procs, FleetProc{
			PID:     pid,
			Name:    comm,
			Agent:   inferProcAgent(comm, cmdLine),
			Command: cmdLine,
		})
	}
	return procs
}

func inferProcAgent(name, cmd string) string {
	low := strings.ToLower(name + " " + cmd)
	switch {
	case strings.Contains(low, "claude"):
		return "claude"
	case strings.Contains(low, "agy") || strings.Contains(low, "antigravity"):
		return "gemini"
	case strings.Contains(low, "grok"):
		return "grok"
	default:
		return "human"
	}
}

func collectFleetProgress(repoRoot string) (*FleetProgress, error) {
	prog := &FleetProgress{}
	vol, err := hostdir.Open(repoRoot)
	if err != nil {
		return nil, err
	}
	defer vol.Close()
	err = progress.Tx(vol, progress.DB, false, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT
			COUNT(*),
			SUM(CASE WHEN native != '' AND native != 'n/a' THEN 1 ELSE 0 END),
			SUM(CASE WHEN parallels != '' AND parallels != 'n/a' THEN 1 ELSE 0 END),
			SUM(CASE WHEN (native = '' OR native = 'n/a') AND (parallels = '' OR parallels = 'n/a') AND started != '' THEN 1 ELSE 0 END)
			FROM capabilities`)
		if err != nil {
			return err
		}
		if st.Step() {
			prog.TotalCaps = st.ColumnInt(0)
			prog.NativeCaps = st.ColumnInt(1)
			prog.ParallelsCaps = st.ColumnInt(2)
			prog.InProgressCaps = st.ColumnInt(3)
		}
		st.Close()

		st, _, err = db.Prepare(`SELECT COUNT(*) FROM events WHERE committed IS NULL`)
		if err == nil {
			if st.Step() {
				prog.PendingEvents = st.ColumnInt(0)
			}
			st.Close()
		}

		st, _, err = db.Prepare(`SELECT id, at, agent, driver, capability, field, value, committed IS NULL
			FROM events ORDER BY id DESC LIMIT 20`)
		if err == nil {
			for st.Step() {
				prog.RecentEvents = append(prog.RecentEvents, FleetProgressEvent{
					ID:         st.ColumnInt(0),
					At:         st.ColumnText(1),
					Agent:      st.ColumnText(2),
					Driver:     st.ColumnText(3),
					Capability: st.ColumnText(4),
					Field:      st.ColumnText(5),
					Value:      st.ColumnText(6),
					Pending:    st.ColumnInt(7) != 0,
				})
			}
			st.Close()
		}

		st, _, err = db.Prepare(`SELECT area, capability, godeep, notes FROM platform_gaps`)
		if err == nil {
			for st.Step() {
				prog.PlatformGaps = append(prog.PlatformGaps, FleetPlatformGap{
					Area:       st.ColumnText(0),
					Capability: st.ColumnText(1),
					GoDeep:     st.ColumnText(2),
					Notes:      st.ColumnText(3),
				})
			}
			st.Close()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return prog, nil
}

func printFleetCLI(w io.Writer, snap FleetSnapshot) {
	fmt.Fprintf(w, "GoDeep Agent Fleet (%s)\n", snap.GeneratedAt.Local().Format("15:04:05"))
	for _, n := range snap.Nodes {
		status := "ONLINE"
		if !n.Online {
			status = "OFFLINE (" + n.Error + ")"
		}
		fmt.Fprintf(w, "\n=== %s (%s/%s) [%s] ===\n", n.Host, n.OS, n.Arch, status)
		if !n.Online {
			continue
		}
		fmt.Fprintf(w, "Worktrees (%d):\n", len(n.Worktrees))
		for _, wt := range n.Worktrees {
			fmt.Fprintf(w, "  - %-22s branch=%-28s agent=%-6s dirty=%d (%s) %s\n",
				wt.Name, wt.Branch, wt.Agent, wt.DirtyCount, wt.LastAge, wt.LastSubject)
		}
		if len(n.Leases) > 0 {
			fmt.Fprintf(w, "Active Leases (%d):\n", len(n.Leases))
			for _, l := range n.Leases {
				fmt.Fprintf(w, "  - %s\n", l.String())
			}
		}
		if n.Progress != nil {
			fmt.Fprintf(w, "Progress: %d total · %d native · %d parallels · %d in-progress · %d platform gaps\n",
				n.Progress.TotalCaps, n.Progress.NativeCaps, n.Progress.ParallelsCaps,
				n.Progress.InProgressCaps, len(n.Progress.PlatformGaps))
		}
	}
}

const fleetDashboardHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>GoDeep Agent Fleet</title>
<style>
  :root {
    --bg: #0f131a; --card: #161b26; --card2: #1c2333; --border: #263044;
    --text: #e2e8f0; --muted: #8b9bb4; --cyan: #7dcfff; --green: #9ece6a;
    --purple: #bb9af7; --orange: #ff9e64; --red: #f7768e; --blue: #7aa2f7;
  }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--text); font: 14px/1.45 "JetBrains Mono", "SF Mono", Consolas, monospace; }
  header {
    display: flex; align-items: center; justify-content: space-between;
    padding: 14px 20px; border-bottom: 1px solid var(--border); background: #121722;
    position: sticky; top: 0; z-index: 10;
  }
  h1 { margin: 0; font-size: 16px; color: var(--cyan); letter-spacing: 0.3px; }
  .meta { color: var(--muted); font-size: 12px; display: flex; gap: 12px; align-items: center; }
  button {
    background: var(--card2); color: var(--text); border: 1px solid var(--border);
    border-radius: 6px; padding: 6px 12px; font: inherit; font-size: 12px; cursor: pointer;
  }
  button:hover { border-color: var(--cyan); color: var(--cyan); }
  main { padding: 18px 20px; max-width: 1520px; margin: 0 auto; display: flex; flex-direction: column; gap: 18px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(460px, 1fr)); gap: 16px; }
  .card { background: var(--card); border: 1px solid var(--border); border-radius: 10px; padding: 14px 16px; overflow-x: auto; min-width: 0; }
  .card h2 { margin: 0 0 10px; font-size: 13px; text-transform: uppercase; letter-spacing: 0.6px; color: var(--muted); display: flex; justify-content: space-between; align-items: center; }
  .pill { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 11px; font-weight: 600; }
  .pill.online { background: rgba(158,206,106,0.15); color: var(--green); }
  .pill.working { background: rgba(158,206,106,0.22); color: var(--green); box-shadow: 0 0 8px rgba(158,206,106,0.35); }
  .pill.idle { background: rgba(139,155,180,0.16); color: var(--muted); }
  .pill.offline { background: rgba(247,118,142,0.15); color: var(--red); }
  .pill.gemini { background: rgba(125,207,255,0.16); color: var(--cyan); }
  .pill.claude { background: rgba(255,158,100,0.18); color: var(--orange); }
  .pill.grok { background: rgba(187,154,247,0.18); color: var(--purple); }
  .pill.human { background: rgba(139,155,180,0.16); color: var(--muted); }
  .pill.dirty { background: rgba(247,118,142,0.18); color: var(--red); }
  .pill.clean { background: rgba(158,206,106,0.14); color: var(--green); }
  .stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 10px; }
  .stat { background: var(--card2); border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; }
  .stat .num { font-size: 22px; font-weight: 700; color: var(--cyan); }
  .stat .lbl { font-size: 11px; color: var(--muted); }
  .wt { background: var(--card2); border: 1px solid var(--border); border-radius: 8px; padding: 10px 12px; margin-bottom: 8px; }
  .wt-top { display: flex; justify-content: space-between; gap: 8px; align-items: center; flex-wrap: wrap; }
  .wt-branch { color: var(--blue); font-weight: 600; }
  .wt-sub { color: var(--muted); font-size: 12px; margin-top: 4px; }
  .dirty-list { margin: 6px 0 0; padding-left: 16px; color: var(--orange); font-size: 11px; }
  .lease { background: rgba(187,154,247,0.1); border: 1px solid rgba(187,154,247,0.35); border-radius: 6px; padding: 6px 10px; margin-bottom: 6px; font-size: 12px; color: var(--purple); }
  table { width: 100%; border-collapse: collapse; font-size: 12px; table-layout: fixed; }
  th, td { text-align: left; padding: 6px 8px; border-bottom: 1px solid var(--border); vertical-align: top; word-break: break-word; }
  .agent-row { background: var(--card2); border: 1px solid var(--border); border-radius: 8px; padding: 8px 10px; margin-bottom: 6px; font-size: 12px; }
  .agent-row.working { border-color: rgba(158,206,106,0.5); }
  th { color: var(--muted); font-weight: 600; }
  .hash { color: var(--blue); }
  .age { color: var(--muted); white-space: nowrap; }
</style>
</head>
<body>
<header>
  <h1>GoDeep Agent Fleet · Mac + Win11</h1>
  <div class="meta">
    <span id="updated">connecting...</span>
    <button onclick="doFetch()">Fetch Origin</button>
    <button onclick="refresh()">Refresh</button>
  </div>
</header>
<main>
  <section class="stats" id="scorecard"></section>
  <section class="grid" id="nodes"></section>
  <section class="grid">
    <div class="card">
      <h2>Recent Agent Commits (All Branches)</h2>
      <table><thead><tr><th>Agent</th><th>Hash</th><th>Message</th><th>Age</th></tr></thead><tbody id="commits"></tbody></table>
    </div>
    <div class="card">
      <h2>Progress DB Events (docs/progress.db)</h2>
      <table><thead><tr><th>Agent</th><th>Driver / Capability</th><th>Change</th></tr></thead><tbody id="events"></tbody></table>
    </div>
  </section>
  <section class="card">
    <h2>Remaining Daily-Driver Platform Gaps (<span id="gap-count">0</span>)</h2>
    <table><thead><tr><th>Area</th><th>Capability</th><th>Status</th><th>Notes</th></tr></thead><tbody id="gaps"></tbody></table>
  </section>
</main>
<script>
const esc = s => String(s ?? '').replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));
async function doFetch() {
  document.getElementById('updated').textContent = 'fetching origin...';
  try { await fetch('/api/fetch', {method:'POST'}); } catch {}
  await refresh();
}
async function refresh() {
  try {
    const r = await fetch('/api/fleet');
    const data = await r.json();
    render(data);
    document.getElementById('updated').textContent = 'live · ' + new Date(data.generated_at).toLocaleTimeString();
  } catch (e) {
    document.getElementById('updated').textContent = 'error: ' + e;
  }
}
function render(data) {
  const nodes = data.nodes || [];
  const prog = (nodes.find(n => n.progress) || {}).progress;
  const sc = document.getElementById('scorecard');
  if (prog) {
    const workingAgents = nodes.reduce((a, n) => a + (n.agents || []).filter(x => x.status === 'working').length, 0);
    const activeProcs = nodes.reduce((a, n) => a + (n.procs ? n.procs.length : 0), 0);
    const activeWT = nodes.reduce((a, n) => a + (n.worktrees ? n.worktrees.length : 0), 0);
    const activeLeases = nodes.reduce((a, n) => a + (n.leases ? n.leases.length : 0), 0);
    sc.innerHTML = [
      [workingAgents, 'Agents Working Now'],
      [activeProcs, 'Live Go/Agent Procs'],
      [activeWT, 'Active Git Worktrees'],
      [prog.native_caps + ' / ' + prog.total_caps, 'Native M1 Pro Confirmed'],
      [(prog.platform_gaps || []).length, 'Platform Parity Gaps Left'],
      [activeLeases, 'Active HW / VM Leases'],
    ].map(([n, l]) => '<div class="stat"><div class="num">' + esc(n) + '</div><div class="lbl">' + esc(l) + '</div></div>').join('');
  }

  document.getElementById('nodes').innerHTML = nodes.map(n => {
    const badge = n.online ? '<span class="pill online">ONLINE · ' + esc(n.os + '/' + n.arch) + '</span>'
                           : '<span class="pill offline">OFFLINE</span>';
    if (!n.online) {
      return '<div class="card"><h2><span>' + esc(n.host) + '</span>' + badge + '</h2><div class="wt-sub">' + esc(n.error || 'unreachable') + '</div></div>';
    }
    const agents = (n.agents || []).length
      ? '<div style="margin-bottom:10px">' + (n.agents || []).map(a =>
          '<div class="agent-row ' + esc(a.status) + '"><div class="wt-top">' +
          '<div><span class="pill ' + esc(a.agent) + '">' + esc(a.agent) + '</span> <strong>' + esc(a.id) + '</strong> <span class="pill ' + esc(a.status) + '">' + esc(a.status.toUpperCase()) + '</span></div>' +
          '<span class="age">' + esc(a.updated_ago) + '</span></div>' +
          '<div class="wt-sub">' + esc(a.summary) + '</div></div>'
        ).join('') + '</div>'
      : '';
    const procs = (n.procs || []).length
      ? '<div style="margin-bottom:10px">' + (n.procs || []).map(p =>
          '<div class="agent-row working"><div class="wt-top"><div><span class="pill ' + esc(p.agent) + '">' + esc(p.name) + '</span> <span class="age">pid ' + esc(p.pid) + '</span></div><span class="pill working">RUNNING</span></div>' +
          '<div class="wt-sub">' + esc(p.command) + '</div></div>'
        ).join('') + '</div>'
      : '';
    const leases = (n.leases || []).length
      ? (n.leases || []).map(l => '<div class="lease">LEASE: ' + esc(l.resource) + ' · ' + esc(l.agent) + ' · ' + esc(l.task || '') + '</div>').join('')
      : '';
    const wts = (n.worktrees || []).map(wt => {
      const dBadge = wt.dirty_count > 0
        ? '<span class="pill dirty">' + wt.dirty_count + ' modified' + (wt.diff_stat ? ' · ' + esc(wt.diff_stat) : '') + '</span>'
        : '<span class="pill clean">clean</span>';
      const files = (wt.dirty_files || []).length
        ? '<ul class="dirty-list">' + wt.dirty_files.map(f => '<li>' + esc(f) + '</li>').join('') + '</ul>'
        : '';
      return '<div class="wt"><div class="wt-top">' +
        '<div><span class="pill ' + esc(wt.agent) + '">' + esc(wt.agent) + '</span> <span class="wt-branch">' + esc(wt.branch) + '</span> <span class="age">(' + esc(wt.name) + ')</span></div>' +
        '<div>' + dBadge + ' <span class="age">' + esc(wt.last_age) + '</span></div></div>' +
        '<div class="wt-sub">' + esc(wt.head) + ' · ' + esc(wt.last_subject) + '</div>' + files + '</div>';
    }).join('');
    return '<div class="card"><h2><span>' + esc(n.host) + '</span>' + badge + '</h2>' + agents + procs + leases + (wts || '<div class="wt-sub">No worktrees</div>') + '</div>';
  }).join('');

  // Merge and deduplicate commits across all online nodes.
  const seen = new Set();
  const commits = [];
  for (const n of nodes) {
    for (const c of (n.commits || [])) {
      if (!seen.has(c.hash)) { seen.add(c.hash); commits.push(c); }
    }
  }
  commits.sort((a, b) => b.timestamp - a.timestamp);
  document.getElementById('commits').innerHTML = commits.slice(0, 20).map(c =>
    '<tr><td><span class="pill ' + esc(c.agent) + '">' + esc(c.agent) + '</span></td>' +
    '<td class="hash">' + esc(c.hash) + '</td>' +
    '<td>' + esc(c.subject) + (c.refs ? ' <span class="age">[' + esc(c.refs) + ']</span>' : '') + '</td>' +
    '<td class="age">' + esc(c.age) + '</td></tr>'
  ).join('');

  const evs = (prog && prog.recent_events) || [];
  document.getElementById('events').innerHTML = evs.slice(0, 18).map(e =>
    '<tr><td><span class="pill ' + esc(e.agent) + '">' + esc(e.agent) + '</span></td>' +
    '<td><strong>' + esc(e.driver) + '</strong><br><span class="age">' + esc(e.capability) + '</span></td>' +
    '<td>' + esc(e.field) + (e.pending ? ' <span class="pill dirty">pending</span>' : '') + '<br><span class="age">' + esc(String(e.value).slice(0, 90)) + '</span></td></tr>'
  ).join('');

  const gaps = (prog && prog.platform_gaps) || [];
  document.getElementById('gap-count').textContent = gaps.length;
  document.getElementById('gaps').innerHTML = gaps.map(g =>
    '<tr><td>' + esc(g.area) + '</td><td><strong>' + esc(g.capability) + '</strong></td>' +
    '<td><span class="pill ' + (g.godeep === 'no' ? 'dirty' : 'claude') + '">' + esc(g.godeep) + '</span></td>' +
    '<td class="age">' + esc(g.notes) + '</td></tr>'
  ).join('');
}
// The next refresh waits for this one: a busy peer can take longer than 3 s.
(async function loop() {
  await refresh();
  setTimeout(loop, 3000);
})();
</script>
</body>
</html>
`

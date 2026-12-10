package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path"
	"runtime"
	"runtime/metrics"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"

	"godeep/apps/focus"
	"godeep/apps/sh"
	"godeep/kernel/dev"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/tty"
	"godeep/kernel/vfs"
	"godeep/pkg/gooutside"
	"godeep/pkg/hostipc"
	"godeep/pkg/settings"

	"godeep/pkg/sqlvfs"
	"godeep/pkg/uitarget"
	"google.golang.org/protobuf/proto"
)

const maxVFSReadBytes = 4 << 20 // 4 MiB preview/editor cap

// startHostIPC starts the hostipc process, which owns the service the
// native UI apps (mac-app, windows-app, linux-app) talk to. It serves
// b.Control, a host's own socket or pipe, when the board has one, and every
// connection handed to the function it returns: sshd's forwards to
// localhost:hostipc.SSHForwardPort (env.HostIPC), which is how another
// computer drives godeep native or Parallels. Those are remote: they can't
// power the machine off.
func startHostIPC(ctx context.Context, tab *proc.Table, env sh.Env, b Board) func(context.Context, net.Conn) error {
	hub := b.UIHub
	if hub == nil {
		hub = hostipc.NewUIHub()
	}
	ln := b.Control
	conns := make(chan net.Conn)
	hp := tab.Spawn(ctx, 0, proc.Spec{
		Name: "hostipc",
		Main: func(pctx context.Context, p *proc.Proc) error {
			svc := &hostIPCService{
				env:     env,
				tab:     tab,
				board:   b,
				hub:     hub,
				procCtx: pctx,
				proc:    p,
				browse:  &browseState{},
				notes:   &notesState{},
			}
			remote := *svc
			remote.remote = true
			if ln != nil {
				if env.Log != nil {
					env.Log.Printf("hostipc: listening on %s", ln.Addr())
				}
				p.Go(func(c context.Context) {
					if err := hostipc.Serve(c, ln, p.Go, svc.handle); err != nil && env.Log != nil {
						env.Log.Printf("hostipc: %v", err)
					}
				})
			}
			for {
				select {
				case <-pctx.Done():
					return nil
				case c := <-conns:
					if !p.Go(func(cctx context.Context) { hostipc.ServeConn(cctx, c, p.Go, remote.handle) }) {
						c.Close()
					}
				}
			}
		},
	})
	return func(ctx context.Context, c net.Conn) error {
		select {
		case conns <- c:
			return nil
		case <-hp.Done():
			return errors.New("hostipc: not running")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type hostIPCService struct {
	env     sh.Env
	tab     *proc.Table
	board   Board
	hub     *hostipc.UIHub
	procCtx context.Context
	proc    *proc.Proc
	// remote: a connection forwarded by sshd from another computer.
	remote bool
	// browse is where the Files view is. A pointer so the local socket and a
	// forwarded connection share it without copying the mutex, and so two
	// windows on one machine see the same place.
	browse *browseState
	// notes is the Notes view's state, shared as browse is.
	notes *notesState
}

func (s *hostIPCService) handle(ctx context.Context, method string, params []byte, st *hostipc.Stream) (any, error) {
	switch method {
	case "daemon.ping":
		return &hostipc.PingResult{
			Version:     Version,
			Goos:        runtime.GOOS,
			Goarch:      runtime.GOARCH,
			GoVersion:   runtime.Version(),
			Gomaxprocs:  int32(runtime.GOMAXPROCS(0)),
			HostPid:     int32(s.board.HostPID),
			BootUnixMs:  s.env.Boot.UnixMilli(),
			UptimeMs:    time.Since(s.env.Boot).Milliseconds(),
			UiConnected: s.hub.Connected(),
		}, nil

	case "daemon.shutdown":
		if s.remote {
			// A desktop app's Quit, from another computer: halting here
			// would power the machine off under whoever is using it.
			return nil, errors.New("daemon.shutdown: not over ssh, it would power off this machine (run halt in its shell)")
		}
		if s.env.Halt != nil {
			s.proc.Go(func(_ context.Context) {
				t := time.NewTimer(80 * time.Millisecond)
				<-t.C
				s.env.Halt()
			})
		}
		return &hostipc.ShutdownResult{ShuttingDown: true}, nil

	case "ui.activate":
		ev := &hostipc.UIEvent{}
		if err := proto.Unmarshal(params, ev); err != nil {
			return nil, err
		}
		if ev.Event == "" {
			ev.Event = "activate"
		}
		handled := s.hub.Notify(ev)
		return &hostipc.HandledResult{Handled: handled}, nil

	case "ui.listen":
		return s.handleUIListen(ctx, st)

	case "catalog.get":
		return s.buildCatalog(ctx), nil

	case "ui.target":
		var p hostipc.UITargetParams
		if len(params) > 0 {
			if err := proto.Unmarshal(params, &p); err != nil {
				return nil, err
			}
		}
		return s.uiTarget(ctx, p.Target)

	case "exec.run":
		return s.handleExecRun(ctx, params, st)

	case "tty.open":
		return s.handleTTYOpen(ctx, params, st)

	case "tty.complete":
		var p hostipc.CompleteParams
		if err := proto.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		start, cands := sh.CompleteLine(ctx, s.env, p.Cwd, p.Line)
		return &hostipc.CompleteResult{Start: int32(start), Candidates: cands}, nil

	case "proc.list":
		return s.listProcs(), nil

	case "proc.goroutines":
		var req hostipc.GoroutineQuery
		if err := proto.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		var pid *int
		if req.Pid != nil {
			v := int(*req.Pid)
			pid = &v
		}
		return s.listGoroutines(pid), nil

	case "proc.kill":
		var kp hostipc.KillParams
		if err := proto.Unmarshal(params, &kp); err != nil {
			return nil, err
		}
		if kp.Pid <= 1 {
			return nil, fmt.Errorf("cannot kill pid %d", kp.Pid)
		}
		if err := s.tab.Kill(int(kp.Pid)); err != nil {
			return nil, err
		}
		return &hostipc.KilledResult{Killed: true}, nil

	case "vfs.volumes":
		return &hostipc.VolumeList{Volumes: s.listVolumes(ctx)}, nil

	case "vfs.readdir":
		var vp hostipc.VFSPathParams
		if len(params) > 0 {
			_ = proto.Unmarshal(params, &vp)
		}
		return s.readDir(ctx, vp.Path)

	case "vfs.read":
		var vp hostipc.VFSPathParams
		if err := proto.Unmarshal(params, &vp); err != nil {
			return nil, err
		}
		return s.readFile(ctx, vp.Path)

	case "vfs.write":
		var wp hostipc.VFSWriteParams
		if err := proto.Unmarshal(params, &wp); err != nil {
			return nil, err
		}
		return nil, s.writeFile(ctx, wp.Path, []byte(wp.Text))

	case "vfs.mkdir":
		var vp hostipc.VFSPathParams
		if err := proto.Unmarshal(params, &vp); err != nil {
			return nil, err
		}
		return nil, s.mkdirVFS(ctx, vp.Path)

	case "vfs.remove":
		var vp hostipc.VFSPathParams
		if err := proto.Unmarshal(params, &vp); err != nil {
			return nil, err
		}
		return nil, s.removeVFS(ctx, vp.Path)

	case "sql.tables":
		var sp hostipc.SQLTablesParams
		if len(params) > 0 {
			_ = proto.Unmarshal(params, &sp)
		}
		return s.sqlTables(ctx, sp.DbPath)

	case "sql.query":
		var sp hostipc.SQLQueryParams
		if err := proto.Unmarshal(params, &sp); err != nil {
			return nil, err
		}
		return s.sqlQuery(ctx, &sp)

	case "focus.status":
		return s.focusStatus(ctx)

	case "focus.hosts":
		return s.focusHosts(ctx)

	case "focus.action":
		var fp hostipc.FocusActionParams
		if err := proto.Unmarshal(params, &fp); err != nil {
			return nil, err
		}
		return s.focusAction(ctx, &fp)

	case "settings.namespaces":
		return s.settingsNamespaces(ctx)

	case "settings.list":
		var req hostipc.NamespaceQuery
		if err := proto.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		return s.settingsList(ctx, req.Namespace)

	case "settings.set":
		var mp hostipc.SettingsMutateParams
		if err := proto.Unmarshal(params, &mp); err != nil {
			return nil, err
		}
		return nil, s.settingsSet(ctx, &mp)

	case "settings.delete":
		var mp hostipc.SettingsMutateParams
		if err := proto.Unmarshal(params, &mp); err != nil {
			return nil, err
		}
		return nil, s.settingsDelete(ctx, &mp)

	case "telemetry.subscribe":
		return s.handleTelemetrySub(ctx, params, st)

	case "ui.view":
		return s.handleUIView(ctx, params, st)

	case "ui.input":
		return s.handleUIInput(ctx, params)

	case "dmesg.subscribe":
		return s.handleDmesgSub(ctx, st)

	case "goshare.status":
		return s.goShareStatus(ctx)

	case "goshare.subscribe":
		return s.handleGoShareSub(ctx, st)

	case "goshare.scan":
		return s.goShareScan(ctx)

	case "goshare.send":
		var p hostipc.GoShareSendParams
		if err := proto.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return s.goShareSend(ctx, &p)

	case "goshare.respond":
		var p hostipc.GoShareRespondParams
		if err := proto.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return s.goShareRespond(ctx, &p)

	case "goshare.untrust":
		var p hostipc.GoShareUntrustParams
		if err := proto.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return s.goShareUntrust(ctx, &p)

	case "goshare.config":
		var p hostipc.GoShareConfigParams
		if err := proto.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return s.goShareConfig(ctx, &p)

	default:
		return nil, fmt.Errorf("unknown method %q", method)
	}
}

func (s *hostIPCService) handleUIListen(ctx context.Context, st *hostipc.Stream) (any, error) {
	ch := s.hub.Subscribe(ctx)
	if err := st.SendResponse(true, &hostipc.Subscribed{Subscribed: true}, ""); err != nil {
		return hostipc.ErrAlreadyResponded, nil
	}
	for {
		select {
		case <-ctx.Done():
			return hostipc.ErrAlreadyResponded, nil
		case ev := <-ch:
			if err := st.WriteMessage(ev); err != nil {
				return hostipc.ErrAlreadyResponded, nil
			}
		}
	}
}

func (s *hostIPCService) buildCatalog(ctx context.Context) *hostipc.CatalogResult {
	var cmds []*hostipc.CommandItem
	seen := map[string]bool{}
	for _, b := range sh.Builtins() {
		if b.Name == "desktop" || b.Name == "wm" {
			continue // replaced natively by GoDeepUI.exe on host
		}
		seen[b.Name] = true
		cmds = append(cmds, &hostipc.CommandItem{
			Name:     b.Name,
			Usage:    b.Usage,
			Kind:     "builtin",
			Category: categorizeCommand(b.Name),
		})
	}
	for _, pg := range prog.All() {
		if seen[pg.Name] || pg.Name == "gotable" {
			continue
		}
		cmds = append(cmds, &hostipc.CommandItem{
			Name:     pg.Name,
			Usage:    pg.Usage,
			Kind:     "program",
			Category: categorizeCommand(pg.Name),
		})
	}
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })

	var feats []*hostipc.FeatureInfo
	for _, f := range sh.Features(s.env) {
		feats = append(feats, &hostipc.FeatureInfo{Name: f.Name(), State: f.State(), Help: f.Help()})
	}

	var ports []*hostipc.PortInfo
	if s.env.Ports != nil {
		for _, pt := range s.env.Ports.List() {
			ports = append(ports, &hostipc.PortInfo{
				Name:    pt.Name(),
				Type:    pt.Type(),
				Calls:   pt.Calls(),
				Servers: int32(pt.Servers()),
			})
		}
	}

	var devs []*hostipc.DeviceInfo
	if s.env.Dev != nil {
		for _, dv := range s.env.Dev.List() {
			devs = append(devs, &hostipc.DeviceInfo{
				Name:       dv.Name,
				Compatible: dv.Compatible,
				State:      string(dv.State),
				Pid:        int32(dv.PID),
				Restarts:   int32(dv.Restarts),
			})
		}
	}

	return &hostipc.CatalogResult{
		Version:  Version,
		Board:    s.board.Info,
		Commands: cmds,
		Features: feats,
		Volumes:  s.listVolumes(ctx),
		Ports:    ports,
		Devices:  devs,
	}
}

func categorizeCommand(name string) string {
	switch name {
	case "ps", "top", "kill", "uptime", "mem", "pprof", "selftest", "date", "jobs", "wait", "fg", "restrict", "halt", "reboot", "kexec":
		return "Processes & Runtime"
	case "ls", "cat", "cp", "mv", "rm", "mkdir", "write", "df", "lsblk", "mkfs.sqlfs", "mount9p", "umount", "sqlite", "less", "edit", "micro", "doc", "notes", "head", "tail", "wc", "grep", "sort", "uniq", "sha256sum", "xxd":
		return "Files & SQLite"
	case "ifconfig", "ping", "curl", "get", "host", "nc", "ssh", "tailscale", "wifi", "bt", "bluetooth", "target", "focus", "browse", "view", "httpd":
		return "Network, Web & Peers"
	case "lsdev", "dmesg", "irqstat", "irqlat", "dmastat", "adt", "devtree", "rtkit", "enable", "probe", "kbd", "kbdlight", "evtest", "gpu":
		return "Devices & Kernel"
	case "go", "build", "git", "claude", "settings", "secrets", "startup", "setenv", "ports", "kvd", "kv", "source", "scripts":
		return "Toolchain & Config"
	default:
		return "General Utilities"
	}
}

func (s *hostIPCService) handleExecRun(ctx context.Context, params []byte, st *hostipc.Stream) (any, error) {
	var ep hostipc.ExecParams
	if err := proto.Unmarshal(params, &ep); err != nil {
		return nil, err
	}
	if strings.TrimSpace(ep.Cmd) == "" {
		return &hostipc.ExecResult{ExitCode: 0}, nil
	}
	start := time.Now()
	cmdEnv := s.env
	cmdEnv.TTY = nil
	cmdEnv.Out = st
	if ep.Cwd != "" {
		cmdEnv.Cwd = ep.Cwd
	}
	child := s.tab.Spawn(ctx, s.proc.PID, proc.Spec{
		Name:   "ui-exec",
		Args:   []string{"-c", ep.Cmd},
		Stdout: st,
		Main:   sh.Main(cmdEnv),
	})
	err := child.Wait(ctx)
	_ = st.SendClose()

	res := &hostipc.ExecResult{
		DurationMs: time.Since(start).Milliseconds(),
	}
	if err != nil {
		res.ExitCode = 1
		res.ErrorText = err.Error()
	}
	return res, nil
}

func (s *hostIPCService) handleTTYOpen(ctx context.Context, params []byte, st *hostipc.Stream) (any, error) {
	var tp hostipc.TTYOpenParams
	if len(params) > 0 {
		_ = proto.Unmarshal(params, &tp)
	}
	if tp.Cols <= 0 {
		tp.Cols = 120
	}
	if tp.Rows <= 0 {
		tp.Rows = 36
	}

	in := make(chan byte, 512)
	stdinEOF := make(chan struct{})
	t := tty.NewFor(s.proc, in, st, tp.Echo)
	defer t.Close()
	t.SetSize(int(tp.Cols), int(tp.Rows))

	s.proc.Go(func(pctx context.Context) {
		defer close(stdinEOF)
		for {
			select {
			case <-ctx.Done():
				return
			case <-pctx.Done():
				return
			case chunk, ok := <-st.Input():
				if !ok {
					return
				}
				for i := 0; i < len(chunk); i++ {
					b := chunk[i]
					if b == '\r' && i+1 < len(chunk) && chunk[i+1] == '\n' {
						continue // collapse CRLF -> LF
					}
					select {
					case in <- b:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	})

	s.proc.Go(func(_ context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case rp := <-st.Resizes():
				t.SetSize(rp.Cols, rp.Rows)
			}
		}
	})

	sessEnv := s.env
	sessEnv.TTY = t
	if tp.Cwd != "" {
		sessEnv.Cwd = tp.Cwd
	}
	child := s.tab.Spawn(ctx, s.proc.PID, proc.Spec{
		Name:   "ui-sh",
		Stdout: t,
		Main:   sh.Main(sessEnv),
	})

	if err := st.SendResponse(true, &hostipc.TTYOpenResult{Pid: int32(child.PID)}, ""); err != nil {
		child.Kill()
		return hostipc.ErrAlreadyResponded, nil
	}

	select {
	case <-child.Done():
	case <-stdinEOF:
		child.Kill()
	case <-ctx.Done():
		child.Kill()
	}
	<-child.Done()
	_ = st.SendClose()
	return hostipc.ErrAlreadyResponded, nil
}

func (s *hostIPCService) listProcs() *hostipc.ProcList {
	gs := proc.Snapshot()
	type tally struct {
		n      int
		states map[string]int
		name   string
	}
	by := map[int]*tally{}
	for _, g := range gs {
		tl := by[g.PID]
		if tl == nil {
			tl = &tally{states: map[string]int{}}
			by[g.PID] = tl
		}
		tl.n++
		tl.states[g.State]++
		if tl.name == "" {
			tl.name = g.Labels["proc"]
		}
	}
	fmtStates := func(m map[string]int) string {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = fmt.Sprintf("%d %s", m[k], k)
		}
		return strings.Join(parts, ", ")
	}
	fmtDur := func(d time.Duration) string {
		if d < time.Second {
			return fmt.Sprintf("%dms", d.Milliseconds())
		}
		return d.Truncate(time.Second).String()
	}

	var out []*hostipc.ProcInfo
	addRow := func(pidStr string, numPID int, ppid, name, state, up string, tl *tally, killable bool) {
		n, st := 0, ""
		if tl != nil {
			n, st = tl.n, fmtStates(tl.states)
		}
		out = append(out, &hostipc.ProcInfo{
			Pid:             pidStr,
			NumericPid:      int32(numPID),
			Ppid:            ppid,
			Name:            name,
			State:           state,
			Uptime:          up,
			Goroutines:      int32(n),
			GoroutineStates: st,
			Killable:        killable,
		})
	}

	addRow("-", -1, "-", "[go runtime]", "running", fmtDur(time.Since(s.env.Boot)), by[-1], false)
	if tl := by[0]; tl != nil {
		addRow("0", 0, "-", "[kernel]", "running", fmtDur(time.Since(s.env.Boot)), tl, false)
	}
	live := map[int]bool{-1: true, 0: true}
	for _, p := range s.tab.List() {
		live[p.PID] = true
		addRow(strconv.Itoa(p.PID), p.PID, strconv.Itoa(p.PPID), p.Name, p.State(),
			fmtDur(time.Since(p.Started)), by[p.PID], p.PID > 1 && p.Name != "hostipc")
	}
	return &hostipc.ProcList{Procs: out}
}

func (s *hostIPCService) listGoroutines(filterPID *int) *hostipc.GoroutineList {
	gs := proc.Snapshot()
	sort.Slice(gs, func(i, j int) bool {
		if gs[i].PID != gs[j].PID {
			return gs[i].PID < gs[j].PID
		}
		return gs[i].ID < gs[j].ID
	})
	var out []*hostipc.GoroutineInfo
	for _, g := range gs {
		if filterPID != nil && g.PID != *filterPID {
			continue
		}
		name := "[go runtime]"
		if g.PID >= 0 {
			name = g.Labels["proc"]
			if name == "" {
				name = "[kernel]"
			}
		}
		fn := g.Where
		if i := strings.LastIndexByte(fn, '/'); i >= 0 {
			fn = fn[i+1:]
		}
		out = append(out, &hostipc.GoroutineInfo{
			Gid:      int64(g.ID),
			Pid:      int32(g.PID),
			Proc:     name,
			State:    g.State,
			Waiting:  g.Waiting,
			Function: fn,
			Locked:   g.Locked,
		})
	}
	return &hostipc.GoroutineList{Goroutines: out}
}

func (s *hostIPCService) listVolumes(ctx context.Context) []*hostipc.VolumeInfo {
	if s.env.FS == nil {
		return nil
	}
	var out []*hostipc.VolumeInfo
	for _, name := range s.env.FS.Names(ctx) {
		v, err := s.env.FS.Open(ctx, name)
		if err != nil {
			continue
		}
		out = append(out, &hostipc.VolumeInfo{
			Name:     name,
			Type:     v.Type(),
			Label:    v.Label(),
			Writable: vfs.IsWritable(v),
		})
	}
	return out
}

func parseVFSArg(raw string) (volName, rel string, isRoot bool, err error) {
	p := strings.TrimSpace(raw)
	if p == "" || p == "/" {
		return "", ".", true, nil
	}
	if strings.HasPrefix(p, "/") {
		trimmed := strings.TrimPrefix(p, "/")
		trimmed = strings.TrimPrefix(trimmed, "Volumes/")
		if trimmed == "" || trimmed == "Volumes" {
			return "", ".", true, nil
		}
		vol, rest, ok := strings.Cut(trimmed, "/")
		if !ok || rest == "" {
			return vol, ".", false, nil
		}
		return vol, path.Clean(rest), false, nil
	}
	if vol, rest, ok := strings.Cut(p, ":"); ok && vol != "" {
		rest = strings.TrimPrefix(rest, "/")
		if rest == "" || rest == "." {
			return vol, ".", false, nil
		}
		return vol, path.Clean(rest), false, nil
	}
	return p, ".", false, nil
}

func joinVFSPath(volName, rel, child string) string {
	if rel == "" || rel == "." {
		return volName + ":" + child
	}
	return volName + ":" + rel + "/" + child
}

func (s *hostIPCService) readDir(ctx context.Context, raw string) (*hostipc.VFSDir, error) {
	if s.env.FS == nil {
		return nil, errors.New("no filesystems")
	}
	volName, rel, isRoot, err := parseVFSArg(raw)
	if err != nil {
		return nil, err
	}
	if isRoot {
		var out []*hostipc.VFSEntry
		for _, v := range s.listVolumes(ctx) {
			out = append(out, &hostipc.VFSEntry{
				Name:  v.Name + ":",
				Path:  v.Name + ":",
				IsDir: true,
				Mode:  v.Type,
			})
		}
		return &hostipc.VFSDir{Entries: out}, nil
	}
	vol, err := s.env.FS.Open(ctx, volName)
	if err != nil {
		return nil, err
	}
	ents, err := fs.ReadDir(vol, rel)
	if err != nil {
		return nil, err
	}
	out := make([]*hostipc.VFSEntry, 0, len(ents))
	for _, e := range ents {
		var sz int64
		var mode, modTime string
		if info, ierr := e.Info(); ierr == nil {
			sz = info.Size()
			mode = info.Mode().String()
			if !info.ModTime().IsZero() {
				modTime = info.ModTime().Local().Format("2006-01-02 15:04")
			}
		}
		out = append(out, &hostipc.VFSEntry{
			Name:    e.Name(),
			Path:    joinVFSPath(volName, rel, e.Name()),
			IsDir:   e.IsDir(),
			Size:    sz,
			Mode:    mode,
			ModTime: modTime,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return &hostipc.VFSDir{Entries: out}, nil
}

func (s *hostIPCService) readFile(ctx context.Context, raw string) (*hostipc.VFSReadResult, error) {
	volName, rel, isRoot, err := parseVFSArg(raw)
	if err != nil || isRoot || rel == "." {
		return nil, fmt.Errorf("%s: not a file", raw)
	}
	vol, err := s.env.FS.Open(ctx, volName)
	if err != nil {
		return nil, err
	}
	f, err := vol.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var totalSize int64
	if st, serr := f.Stat(); serr == nil {
		if st.IsDir() {
			return nil, fmt.Errorf("%s: is a directory", raw)
		}
		totalSize = st.Size()
	}
	buf := make([]byte, maxVFSReadBytes+1)
	n := 0
	for n < len(buf) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		r, rerr := f.Read(buf[n:])
		n += r
		if rerr != nil {
			break
		}
	}
	truncated := n > maxVFSReadBytes
	if truncated {
		n = maxVFSReadBytes
	}
	data := buf[:n]
	if totalSize == 0 {
		totalSize = int64(n)
	}
	isBin := false
	for _, b := range data[:min(len(data), 8192)] {
		if b == 0 {
			isBin = true
			break
		}
	}
	if !isBin && !utf8.Valid(data) {
		isBin = true
	}
	res := &hostipc.VFSReadResult{
		Path:      volName + ":" + rel,
		Size:      totalSize,
		Truncated: truncated,
		IsBinary:  isBin,
		Writable:  vfs.IsWritable(vol),
	}
	if !isBin {
		res.Text = string(data)
	}
	return res, nil
}

func (s *hostIPCService) writeFile(ctx context.Context, raw string, data []byte) error {
	volName, rel, isRoot, err := parseVFSArg(raw)
	if err != nil || isRoot || rel == "." {
		return fmt.Errorf("%s: invalid file path", raw)
	}
	vol, err := s.env.FS.Open(ctx, volName)
	if err != nil {
		return err
	}
	if !vfs.IsWritable(vol) {
		return fmt.Errorf("%s: %w", volName, vfs.ErrReadOnly)
	}
	w := vol.(vfs.Writable)
	dir := ""
	for _, part := range strings.Split(path.Dir(rel), "/") {
		if part == "" || part == "." {
			continue
		}
		dir = path.Join(dir, part)
		_ = w.Mkdir(dir)
	}
	return w.WriteFile(rel, data)
}

func (s *hostIPCService) mkdirVFS(ctx context.Context, raw string) error {
	volName, rel, isRoot, err := parseVFSArg(raw)
	if err != nil || isRoot || rel == "." {
		return fmt.Errorf("%s: invalid directory path", raw)
	}
	vol, err := s.env.FS.Open(ctx, volName)
	if err != nil {
		return err
	}
	if !vfs.IsWritable(vol) {
		return fmt.Errorf("%s: %w", volName, vfs.ErrReadOnly)
	}
	return vol.(vfs.Writable).Mkdir(rel)
}

func (s *hostIPCService) removeVFS(ctx context.Context, raw string) error {
	volName, rel, isRoot, err := parseVFSArg(raw)
	if err != nil || isRoot || rel == "." {
		return fmt.Errorf("%s: invalid path", raw)
	}
	vol, err := s.env.FS.Open(ctx, volName)
	if err != nil {
		return err
	}
	if !vfs.IsWritable(vol) {
		return fmt.Errorf("%s: %w", volName, vfs.ErrReadOnly)
	}
	return vol.(vfs.Writable).Remove(rel)
}

func (s *hostIPCService) openSQLite(ctx context.Context, dbPath string) (*sqlite3.Conn, func(), error) {
	if strings.TrimSpace(dbPath) == "" {
		dbPath = "GODEEPDATA:" + settings.File
	}
	volName, rel, isRoot, err := parseVFSArg(dbPath)
	if err != nil || isRoot || rel == "." {
		return nil, nil, fmt.Errorf("sqlite: expected VOLUME:PATH, got %q", dbPath)
	}
	vol, err := s.env.FS.Open(ctx, volName)
	if err != nil {
		return nil, nil, err
	}
	if vfs.IsWritable(vol) {
		w := vol.(vfs.Writable)
		dir := ""
		for _, part := range strings.Split(path.Dir(rel), "/") {
			if part == "" || part == "." {
				continue
			}
			dir = path.Join(dir, part)
			_ = w.Mkdir(dir)
		}
	}
	// Ensure godeep.db schema exists when opening the default settings DB.
	if volName == "GODEEPDATA" && rel == settings.File {
		_, _ = settings.Open(vol).Query(ctx, "SELECT 1", true)
	}
	sv, err := sqlvfs.Register(vol)
	if err != nil {
		return nil, nil, err
	}
	db, err := sqlite3.Open(sv.URI(rel))
	if err != nil {
		sv.Close()
		return nil, nil, err
	}
	db.SetInterrupt(ctx)
	cleanup := func() {
		_ = db.Close()
		_ = sv.Close()
	}
	return db, cleanup, nil
}

func (s *hostIPCService) sqlTables(ctx context.Context, dbPath string) (*hostipc.SQLTableList, error) {
	db, cleanup, err := s.openSQLite(ctx, dbPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	st, _, err := db.Prepare(`SELECT name, type FROM sqlite_schema WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	type pair struct{ name, kind string }
	var items []pair
	for st.Step() {
		items = append(items, pair{name: st.ColumnText(0), kind: st.ColumnText(1)})
	}
	_ = st.Close()

	out := make([]*hostipc.SQLTableInfo, 0, len(items))
	for _, it := range items {
		quoted := `"` + strings.ReplaceAll(it.name, `"`, `""`) + `"`
		cst, _, cerr := db.Prepare("PRAGMA table_info(" + quoted + ")")
		var cols []*hostipc.SQLColumnInfo
		if cerr == nil && cst != nil {
			for cst.Step() {
				cols = append(cols, &hostipc.SQLColumnInfo{
					Name:       cst.ColumnText(1),
					Type:       cst.ColumnText(2),
					NotNull:    cst.ColumnInt(3) != 0,
					PrimaryKey: cst.ColumnInt(5) != 0,
				})
			}
			_ = cst.Close()
		}
		out = append(out, &hostipc.SQLTableInfo{Name: it.name, Kind: it.kind, Columns: cols})
	}
	return &hostipc.SQLTableList{Tables: out}, nil
}

func (s *hostIPCService) sqlQuery(ctx context.Context, sp *hostipc.SQLQueryParams) (*hostipc.SQLQueryResult, error) {
	if strings.TrimSpace(sp.Sql) == "" {
		return nil, errors.New("empty SQL statement")
	}
	limit := sp.Limit
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	start := time.Now()
	db, cleanup, err := s.openSQLite(ctx, sp.DbPath)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	var last *hostipc.SQLQueryResult
	for rest := strings.TrimSpace(sp.Sql); rest != ""; rest = strings.TrimSpace(rest) {
		st, tail, perr := db.Prepare(rest)
		if perr != nil {
			return nil, perr
		}
		rest = tail
		if st == nil {
			continue
		}
		colCount := st.ColumnCount()
		cols := make([]string, colCount)
		for i := range cols {
			cols[i] = st.ColumnName(i)
		}
		var rows []*hostipc.StringRow
		truncated := false
		for st.Step() {
			if int32(len(rows)) >= limit {
				truncated = true
				break
			}
			row := make([]string, colCount)
			for i := range row {
				if st.ColumnType(i) == sqlite3.NULL {
					row[i] = "NULL"
				} else {
					row[i] = st.ColumnText(i)
				}
			}
			rows = append(rows, &hostipc.StringRow{Cells: row})
		}
		serr := st.Err()
		_ = st.Close()
		if serr != nil {
			return nil, serr
		}
		last = &hostipc.SQLQueryResult{
			Columns:   cols,
			Rows:      rows,
			RowCount:  int32(len(rows)),
			Truncated: truncated,
			ElapsedMs: time.Since(start).Milliseconds(),
		}
	}
	if last == nil {
		last = &hostipc.SQLQueryResult{}
	}
	last.ElapsedMs = time.Since(start).Milliseconds()
	return last, nil
}

func (s *hostIPCService) openSettings(ctx context.Context) (*settings.Store, error) {
	if s.env.FS == nil {
		return nil, errors.New("no filesystems")
	}
	vol, err := s.env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return nil, err
	}
	return settings.Open(vol), nil
}

func (s *hostIPCService) focusStatus(ctx context.Context) (*hostipc.FocusStatusResult, error) {
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil, err
	}
	_ = focus.SeedConfig(ctx, st)
	pol, err := focus.Load(ctx, st)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	active := pol.Active && now.Before(pol.End)
	res := &hostipc.FocusStatusResult{
		Active:       active,
		BlockedHosts: pol.Block,
		AllowedHosts: pol.Allow,
		HostNote:     focus.HostNoteStore(ctx, st),
	}
	if active {
		res.EndsAt = pol.End.Local().Format("2006-01-02 15:04:05")
		res.RemainingSec = int64(pol.End.Sub(now).Seconds())
	}
	// The whole computer: the hosts file and the firewall godeep applied
	// with the block (ApplyIfNeeded).
	inSync := focus.SystemInSync(ctx, st, pol, now)
	res.HostsInSync = &inSync
	return res, nil
}

func (s *hostIPCService) focusHosts(ctx context.Context) (*hostipc.FocusHostsResult, error) {
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil, err
	}
	_ = focus.SeedConfig(ctx, st)
	pol, err := focus.Load(ctx, st)
	if err != nil {
		return nil, err
	}
	hf, err := focus.PlanHostsStore(ctx, st, pol)
	if err != nil {
		return nil, err
	}
	res := &hostipc.FocusHostsResult{Path: hf.Path, Content: hf.Want, InSync: hf.InSync, Names: hf.Names, Cleared: hf.Cleared}
	res.Firewall, res.FirewallExempt = focus.PlanFirewall(ctx, pol)
	if pol.Active {
		res.EndsAt = pol.End.UTC().Format(time.RFC3339)
	}
	return res, nil
}

func (s *hostIPCService) focusAction(ctx context.Context, fp *hostipc.FocusActionParams) (*hostipc.FocusStatusResult, error) {
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	// Each entry of Hosts may hold several sites ("cnn.com, foxnews.com",
	// a pasted list, URLs). One bad site doesn't stop the rest: it is
	// reported in Rejected, and the good ones in Changed.
	var sites []string
	for _, h := range fp.Hosts {
		sites = append(sites, focus.SplitSites(h)...)
	}
	var changed, rejected []string
	each := func(fn func(string) (string, error)) error {
		if len(sites) == 0 {
			return errors.New("focus: no site given (try cnn.com)")
		}
		for _, h := range sites {
			c, err := fn(h)
			if err != nil {
				rejected = append(rejected, h+": "+strings.TrimPrefix(err.Error(), "focus: "))
				continue
			}
			changed = append(changed, c)
		}
		if len(changed) == 0 {
			return errors.New("focus: " + strings.Join(rejected, "; "))
		}
		return nil
	}
	var fresh bool
	switch fp.Action {
	case "block":
		err = each(func(h string) (string, error) { return focus.AddBlock(ctx, st, h) })
	case "unblock":
		err = each(func(h string) (string, error) { return focus.RemoveBlock(ctx, st, h, now) })
	case "allow":
		err = each(func(h string) (string, error) { return focus.AddAllow(ctx, st, h, now) })
	case "unallow":
		err = each(func(h string) (string, error) { return focus.RemoveAllow(ctx, st, h) })
	case "start":
		end, err := focus.ParseEnd(fp.Spec, now)
		if err != nil {
			return nil, err
		}
		before, lerr := focus.Load(ctx, st)
		if lerr != nil {
			return nil, lerr
		}
		if _, err := focus.Begin(ctx, st, now, end); err != nil {
			return nil, err
		}
		// A block that was not already running is undone if the computer
		// does not take it, so the same length can be started again.
		fresh = !before.Active || !now.Before(before.End)
	case "stop":
		if err := focus.End(ctx, st, now); err != nil {
			return nil, err
		}
	case "apply":
		// The block already applies itself. This remains for a computer
		// that fell out of step afterwards.
	default:
		return nil, fmt.Errorf("unknown focus action %q", fp.Action)
	}
	if err != nil {
		return nil, err
	}
	msg, aerr := focus.ApplyIfNeeded(ctx, st)
	if aerr != nil && fresh {
		_ = focus.AbandonStart(ctx, st)
	}
	res, err := s.focusStatus(ctx)
	if err != nil {
		return nil, err
	}
	if aerr != nil {
		res.SyncNote = aerr.Error()
	} else if msg != "" {
		res.SyncNote = msg
	}
	if pol, lerr := focus.Load(ctx, st); lerr == nil {
		res.HostNote = focus.HostNoteStore(ctx, st)
		inSync := focus.SystemInSync(ctx, st, pol, time.Now())
		res.HostsInSync = &inSync
	}
	res.Changed, res.Rejected = changed, rejected
	return res, nil
}

func (s *hostIPCService) settingsNamespaces(ctx context.Context) (*hostipc.NamespaceList, error) {
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil, err
	}
	nss, err := st.Namespaces(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(nss))
	for _, n := range nss {
		out = append(out, n.Name)
	}
	return &hostipc.NamespaceList{Namespaces: out}, nil
}

// uiTarget is target's column of the ui_targets table (pkg/uitarget):
// the fields the native UI app on that target reads. It seeds the
// defaults first, so a new field reaches an old godeep.db.
func (s *hostIPCService) uiTarget(ctx context.Context, target string) (*hostipc.UITargetResult, error) {
	if target == "" {
		target = uitarget.Current()
	}
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil, err
	}
	if err := uitarget.Seed(ctx, st); err != nil {
		return nil, err
	}
	fields, err := uitarget.Column(ctx, st, target)
	if err != nil {
		return nil, err
	}
	return &hostipc.UITargetResult{Target: target, Fields: fields}, nil
}

func (s *hostIPCService) settingsList(ctx context.Context, ns string) (*hostipc.SettingsList, error) {
	st, err := s.openSettings(ctx)
	if err != nil {
		return nil, err
	}
	items, err := st.List(ctx, ns)
	if err != nil {
		return nil, err
	}
	out := make([]*hostipc.SettingsItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, &hostipc.SettingsItemDTO{
			Namespace: ns,
			Key:       it.Key,
			Value:     string(it.Value),
			Updated:   it.Updated.Local().Format("2006-01-02 15:04:05"),
		})
	}
	return &hostipc.SettingsList{Items: out}, nil
}

func (s *hostIPCService) settingsSet(ctx context.Context, mp *hostipc.SettingsMutateParams) error {
	st, err := s.openSettings(ctx)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(mp.Value)
	var js json.RawMessage
	if json.Valid([]byte(raw)) {
		js = json.RawMessage(raw)
	} else {
		b, _ := json.Marshal(mp.Value)
		js = b
	}
	return st.Put(ctx, mp.Namespace, mp.Key, js)
}

func (s *hostIPCService) settingsDelete(ctx context.Context, mp *hostipc.SettingsMutateParams) error {
	st, err := s.openSettings(ctx)
	if err != nil {
		return err
	}
	return st.Delete(ctx, mp.Namespace, mp.Key)
}

func (s *hostIPCService) sampleTelemetry(ctx context.Context) *hostipc.TelemetrySnapshot {
	names := []string{
		"/sched/goroutines:goroutines",
		"/memory/classes/heap/objects:bytes",
		"/memory/classes/total:bytes",
		"/gc/cycles/total:gc-cycles",
		"/cpu/classes/user:cpu-seconds",
	}
	samples := make([]metrics.Sample, len(names))
	for i, n := range names {
		samples[i].Name = n
	}
	metrics.Read(samples)

	snap := &hostipc.TelemetrySnapshot{
		UptimeMs:   time.Since(s.env.Boot).Milliseconds(),
		Gomaxprocs: int32(runtime.GOMAXPROCS(0)),
		ProcCount:  int32(len(s.tab.List())),
	}
	for _, sm := range samples {
		switch sm.Name {
		case "/sched/goroutines:goroutines":
			if sm.Value.Kind() == metrics.KindUint64 {
				snap.Goroutines = sm.Value.Uint64()
			}
		case "/memory/classes/heap/objects:bytes":
			if sm.Value.Kind() == metrics.KindUint64 {
				snap.HeapBytes = sm.Value.Uint64()
			}
		case "/memory/classes/total:bytes":
			if sm.Value.Kind() == metrics.KindUint64 {
				snap.TotalBytes = sm.Value.Uint64()
			}
		case "/gc/cycles/total:gc-cycles":
			if sm.Value.Kind() == metrics.KindUint64 {
				snap.GcCycles = sm.Value.Uint64()
			}
		case "/cpu/classes/user:cpu-seconds":
			if sm.Value.Kind() == metrics.KindFloat64 {
				snap.UserCpuSeconds = sm.Value.Float64()
			}
		}
	}
	if fs, err := s.focusStatus(ctx); err == nil {
		snap.FocusActive = fs.Active
	}
	if s.env.GoShare != nil {
		gs := s.env.GoShare.Status(ctx)
		snap.GosharePending = int32(gs.PendingCount)
		snap.GosharePeers = int32(len(gs.Peers))
	}
	return snap
}

func (s *hostIPCService) handleTelemetrySub(ctx context.Context, params []byte, st *hostipc.Stream) (any, error) {
	var req hostipc.TelemetryQuery
	if err := proto.Unmarshal(params, &req); err != nil {
		return nil, err
	}
	iv := time.Duration(req.IntervalMs) * time.Millisecond
	if iv < 250*time.Millisecond {
		iv = time.Second
	}
	if err := st.SendResponse(true, &hostipc.Subscribed{Subscribed: true}, ""); err != nil {
		return hostipc.ErrAlreadyResponded, nil
	}
	_ = st.WriteMessage(s.sampleTelemetry(ctx))

	ticker := time.NewTicker(iv)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return hostipc.ErrAlreadyResponded, nil
		case <-ticker.C:
			if err := st.WriteMessage(s.sampleTelemetry(ctx)); err != nil {
				return hostipc.ErrAlreadyResponded, nil
			}
		}
	}
}

func (s *hostIPCService) handleDmesgSub(ctx context.Context, st *hostipc.Stream) (any, error) {
	if err := st.SendResponse(true, &hostipc.Subscribed{Subscribed: true}, ""); err != nil {
		return hostipc.ErrAlreadyResponded, nil
	}
	if s.env.Log == nil {
		_ = st.SendClose()
		return hostipc.ErrAlreadyResponded, nil
	}
	// Subscribe before taking initial snapshot so no lines between Bytes() and Follow() are missed.
	ch := s.env.Log.Follow(ctx)
	if initial := s.env.Log.Bytes(); len(initial) > 0 {
		if err := st.WriteData(initial); err != nil {
			return hostipc.ErrAlreadyResponded, nil
		}
	}
	for {
		select {
		case <-ctx.Done():
			return hostipc.ErrAlreadyResponded, nil
		case line, ok := <-ch:
			if !ok {
				return hostipc.ErrAlreadyResponded, nil
			}
			if err := st.WriteData(line); err != nil {
				return hostipc.ErrAlreadyResponded, nil
			}
		}
	}
}

var _ dev.Feature

func (s *hostIPCService) goShareStatus(ctx context.Context) (*hostipc.GoShareStatusResult, error) {
	if s.env.GoShare == nil {
		return nil, errors.New("goshare: service not running")
	}
	st := s.env.GoShare.Status(ctx)
	peers := make([]*hostipc.GoSharePeerDTO, 0, len(st.Peers))
	for _, p := range st.Peers {
		peers = append(peers, toPeerDTO(p))
	}
	trusted := make([]*hostipc.GoShareTrustedDTO, 0, len(st.Trusted))
	for _, t := range st.Trusted {
		trusted = append(trusted, &hostipc.GoShareTrustedDTO{
			Id:            t.ID,
			Name:          t.Name,
			PubKey:        t.PubKey,
			TailscaleNode: t.TailscaleNode,
			AddedAt:       t.AddedAt.Format(time.RFC3339),
		})
	}
	transfers := make([]*hostipc.GoShareTransferDTO, 0, len(st.Transfers))
	for _, tr := range st.Transfers {
		transfers = append(transfers, toTransferDTO(tr))
	}
	transports := append([]string{}, st.Transports...)
	if transports == nil {
		transports = []string{}
	}
	return &hostipc.GoShareStatusResult{
		Id:                 st.ID,
		PubKey:             st.PubKey,
		Name:               st.Name,
		Os:                 st.OS,
		ListenAddr:         st.ListenAddr,
		ListenPort:         int32(st.ListenPort),
		HttpPort:           int32(st.HTTPPort),
		Inbox:              st.Inbox,
		InboxHostPath:      st.InboxHostPath,
		AutoTrustTailscale: st.AutoTrustTailscale,
		TailscaleRunning:   st.TailscaleRunning,
		TailscaleIp:        st.TailscaleIP,
		TailscaleDns:       st.TailscaleDNS,
		Transports:         transports,
		Peers:              peers,
		Trusted:            trusted,
		Transfers:          transfers,
		PendingCount:       int32(st.PendingCount),
	}, nil
}

func (s *hostIPCService) goShareScan(ctx context.Context) (*hostipc.GoShareStatusResult, error) {
	if s.env.GoShare == nil {
		return nil, errors.New("goshare: service not running")
	}
	s.env.GoShare.RefreshPeers(ctx)
	return s.goShareStatus(ctx)
}

func (s *hostIPCService) goShareSend(ctx context.Context, p *hostipc.GoShareSendParams) (*hostipc.GoShareTransferDTO, error) {
	if s.env.GoShare == nil {
		return nil, errors.New("goshare: service not running")
	}
	tr, err := s.env.GoShare.SendFiles(ctx, p.Target, p.Paths)
	if err != nil {
		return nil, err
	}
	return toTransferDTO(tr), nil
}

func (s *hostIPCService) goShareRespond(ctx context.Context, p *hostipc.GoShareRespondParams) (*hostipc.OKResult, error) {
	if s.env.GoShare == nil {
		return nil, errors.New("goshare: service not running")
	}
	if err := s.env.GoShare.Respond(ctx, p.TransferId, p.Accept, p.Trust); err != nil {
		return nil, err
	}
	return &hostipc.OKResult{Ok: true}, nil
}

func (s *hostIPCService) goShareUntrust(ctx context.Context, p *hostipc.GoShareUntrustParams) (*hostipc.OKResult, error) {
	if s.env.GoShare == nil {
		return nil, errors.New("goshare: service not running")
	}
	if err := s.env.GoShare.Untrust(ctx, p.Id); err != nil {
		return nil, err
	}
	return &hostipc.OKResult{Ok: true}, nil
}

func (s *hostIPCService) goShareConfig(ctx context.Context, p *hostipc.GoShareConfigParams) (*hostipc.GoShareStatusResult, error) {
	if s.env.GoShare == nil {
		return nil, errors.New("goshare: service not running")
	}
	if err := s.env.GoShare.SetConfig(ctx, p.DeviceName, p.Inbox, p.AutoTrustTailscale); err != nil {
		return nil, err
	}
	return s.goShareStatus(ctx)
}

func (s *hostIPCService) handleGoShareSub(ctx context.Context, st *hostipc.Stream) (any, error) {
	if err := st.SendResponse(true, &hostipc.Subscribed{Subscribed: true}, ""); err != nil {
		return hostipc.ErrAlreadyResponded, nil
	}
	if s.env.GoShare == nil {
		_ = st.SendClose()
		return hostipc.ErrAlreadyResponded, nil
	}
	ch := s.env.GoShare.Subscribe(ctx)
	for {
		select {
		case <-ctx.Done():
			return hostipc.ErrAlreadyResponded, nil
		case ev, ok := <-ch:
			if !ok {
				return hostipc.ErrAlreadyResponded, nil
			}
			dto := &hostipc.GoShareEventDTO{Kind: ev.Kind}
			if ev.Transfer != nil {
				dto.Transfer = toTransferDTO(*ev.Transfer)
			}
			if ev.Peer != nil {
				dto.Peer = toPeerDTO(*ev.Peer)
			}
			if err := st.WriteMessage(dto); err != nil {
				return hostipc.ErrAlreadyResponded, nil
			}
		}
	}
}

func toPeerDTO(p gooutside.PeerRecord) *hostipc.GoSharePeerDTO {
	return &hostipc.GoSharePeerDTO{
		Id:           p.ID,
		PubKey:       p.PubKey,
		Name:         p.Name,
		Os:           p.OS,
		Addr:         p.Addr,
		Port:         int32(p.Port),
		Transport:    p.Transport,
		TailscaleDns: p.TailscaleDNS,
		OnTailnet:    p.OnTailnet,
		SameUser:     p.SameUser,
		Online:       p.Online,
		Trusted:      p.Trusted,
		LastSeen:     p.LastSeen.Format(time.RFC3339),
	}
}

func toTransferDTO(tr gooutside.ShareTransfer) *hostipc.GoShareTransferDTO {
	files := make([]*hostipc.GoShareFileDTO, 0, len(tr.Files))
	for _, f := range tr.Files {
		files = append(files, &hostipc.GoShareFileDTO{Name: f.Name, Size: f.Size, Mime: f.MIME})
	}
	saved := make([]string, len(tr.SavedPaths))
	copy(saved, tr.SavedPaths)
	return &hostipc.GoShareTransferDTO{
		Id:         tr.ID,
		Direction:  tr.Direction,
		PeerId:     tr.PeerID,
		PeerName:   tr.PeerName,
		PeerOs:     tr.PeerOS,
		PeerAddr:   tr.PeerAddr,
		Transport:  tr.Transport,
		Files:      files,
		SavedPaths: saved,
		TotalBytes: tr.TotalBytes,
		DoneBytes:  tr.DoneBytes,
		State:      tr.State,
		Error:      tr.Error,
		CreatedAt:  tr.CreatedAt.Format(time.RFC3339),
		UpdatedAt:  tr.UpdatedAt.Format(time.RFC3339),
		Trusted:    tr.Trusted,
	}
}

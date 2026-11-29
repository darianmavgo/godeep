// Command pdlook gives visual feedback from godeep running in Parallels:
// it plays a scenario on the desktop, captures every step two ways (what
// Parallels shows, prlctl capture; what the guest composed, `look png`)
// with the guest's own idea of the scene (`look state`), checks them for
// obvious visual bugs, and writes a report a person or Claude can read.
//
//	pdlook -scenario tools/pdlook/scenarios/desktop.look [-boot] [-approve]
//
// Scenario lines (# comments):
//
//	desktop:N          wait for ssh (90 s); unless a desktop answers, start `desktop -n N &`
//	                   on the serial console (it must outlive ssh) and wait for it
//	serial:LINE        type LINE + Enter on the serial console
//	ssh:CMD            run CMD in a godeep shell over ssh (output in the log)
//	look:ARGS          ssh `look ARGS` (key super+enter, type 'ls\n', click 100 200)
//	key:COMBO...       = look:key COMBO...
//	type:TEXT          = look:type TEXT (TEXT may use \n \e \t)
//	click:X,Y[,BTN]    = look:click X Y BTN
//	waitdesk:          wait (30 s) until the desktop answers `look state`
//	waittext:TEXT      wait (10 s) until some terminal shows TEXT
//	expecttext:TEXT    a finding (in the next shot) unless some terminal shows TEXT within 3 s
//	waitterms:N        wait (10 s) until N terminals are visible
//	sleep:DURATION     e.g. 300ms
//	shot:NAME          capture, check, add to the report
//
// Output goes to OUT/<scenario>/ (default bin/parallels/look): NN-NAME.host.png,
// .guest.png, .state.json, .diff.png / .crop-K.png when something's
// wrong, serial.log, dmesg.txt, steps.log and report.md. latest/ is a copy
// of the last run. With golden PNGs (tools/pdlook/golden/<scenario>/NAME.png)
// each shot is also compared with its approved look; -approve makes the
// current guest frames the golden ones. Exit status 1 if anything was found.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	vm       = flag.String("vm", "GoDeep", "Parallels VM name")
	scenario = flag.String("scenario", "tools/pdlook/scenarios/desktop.look", "scenario file")
	outDir   = flag.String("out", "bin/parallels/look", "output directory")
	golden   = flag.String("golden", "tools/pdlook/golden", "golden PNG directory")
	approve  = flag.Bool("approve", false, "save this run's guest frames as the golden ones")
	sshKey   = flag.String("key", "bin/ssh/id_ed25519", "ssh private key")
	knownH   = flag.String("known", "bin/ssh/known_hosts", "ssh known_hosts file")
	host     = flag.String("host", "", "godeep's address (default: the VM's DHCP lease)")
	sock     = flag.String("sock", "bin/parallels/serial.sock", "the VM's serial socket")
	noHost   = flag.Bool("nohost", false, "skip prlctl capture (guest frames only)")
)

type run struct {
	dir      string
	name     string
	ip       string
	steps    *os.File
	serial   net.Conn
	serialMu sync.Mutex
	serLog   bytes.Buffer
	shots    []shotReport
	expect   []Finding // expecttext: failures, added to the next shot
	total    int
}

type shotReport struct {
	n        int
	name     string
	files    []string
	findings []Finding
	notes    []string
}

func main() {
	flag.Parse()
	r := &run{name: strings.TrimSuffix(filepath.Base(*scenario), filepath.Ext(*scenario))}
	r.dir = filepath.Join(*outDir, r.name)
	os.RemoveAll(r.dir)
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		fail(err)
	}
	var err error
	if r.steps, err = os.Create(filepath.Join(r.dir, "steps.log")); err != nil {
		fail(err)
	}
	r.ip = *host
	if r.ip == "" {
		if r.ip, err = vmIP(*vm); err != nil {
			fail(err)
		}
	}
	r.logf("vm %s at %s", *vm, r.ip)
	r.openSerial()

	f, err := os.Open(*scenario)
	if err != nil {
		fail(err)
	}
	sc := bufio.NewScanner(f)
	line := 0
	stepErr := error(nil)
	for sc.Scan() {
		line++
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		r.logf("step %d: %s", line, s)
		if err := r.step(s); err != nil {
			stepErr = fmt.Errorf("%s:%d: %s: %w", *scenario, line, s, err)
			r.logf("FAIL %v", stepErr)
			r.shot(fmt.Sprintf("failed-step-%d", line)) // what the screen looked like
			break
		}
	}
	f.Close()

	if out, err := r.ssh("dmesg"); err == nil {
		os.WriteFile(filepath.Join(r.dir, "dmesg.txt"), out, 0o644)
	}
	r.closeSerial()
	report := r.report(stepErr)
	latest := filepath.Join(*outDir, "latest")
	os.RemoveAll(latest)
	exec.Command("cp", "-R", r.dir, latest).Run()
	fmt.Printf("pdlook: %d shots, %d findings; report: %s\n", len(r.shots), r.total, report)
	if stepErr != nil {
		fmt.Println("pdlook: step failed:", stepErr)
	}
	if stepErr != nil || r.total > 0 {
		os.Exit(1)
	}
}

func (r *run) logf(format string, a ...any) {
	fmt.Fprintf(r.steps, time.Now().Format("15:04:05.000 ")+format+"\n", a...)
}

func (r *run) step(s string) error {
	kind, arg, _ := strings.Cut(s, ":")
	switch kind {
	case "serial":
		return r.serialSend(arg)
	case "ssh":
		out, err := r.ssh(arg)
		r.logf("%s", out)
		return err
	case "look":
		_, err := r.ssh("look " + arg)
		return err
	case "key":
		_, err := r.ssh("look key " + arg)
		return err
	case "type":
		_, err := r.ssh("look type " + shQuote(arg))
		return err
	case "click":
		_, err := r.ssh("look click " + strings.ReplaceAll(arg, ",", " "))
		return err
	case "sleep":
		d, err := time.ParseDuration(arg)
		if err != nil {
			return err
		}
		time.Sleep(d)
		return nil
	case "desktop":
		if err := r.waitSSH(90 * time.Second); err != nil {
			return err
		}
		if _, err := r.state(); err == nil {
			r.logf("a desktop is already running: using it")
			return nil
		}
		if err := r.serialSend("desktop -n " + arg + " &"); err != nil {
			return err
		}
		return r.waitState(30*time.Second, "the desktop", func(State) bool { return true })
	case "waitdesk":
		return r.waitState(30*time.Second, "the desktop", func(State) bool { return true })
	case "waittext":
		return r.waitState(10*time.Second, strconv.Quote(arg), func(s State) bool {
			for _, t := range s.Terminals {
				if strings.Contains(strings.Join(t.Lines, "\n"), arg) {
					return true
				}
			}
			return false
		})
	case "expecttext":
		err := r.waitState(3*time.Second, strconv.Quote(arg), func(s State) bool {
			for _, t := range s.Terminals {
				if strings.Contains(strings.Join(t.Lines, "\n"), arg) {
					return true
				}
			}
			return false
		})
		if err != nil {
			r.expect = append(r.expect, Finding{"expect", fmt.Sprintf("no terminal shows %q (the guest's own cells; the scenario continued)", arg), image.Rectangle{}})
		}
		return nil
	case "waitterms":
		n, err := strconv.Atoi(arg)
		if err != nil {
			return err
		}
		return r.waitState(10*time.Second, arg+" terminals", func(s State) bool {
			k := 0
			for _, t := range s.Terminals {
				if s.Windows[t.Window].Visible {
					k++
				}
			}
			return k == n
		})
	case "shot":
		r.shot(arg)
		return nil
	}
	return fmt.Errorf("unknown step %q", kind)
}

func (r *run) waitSSH(d time.Duration) error {
	end := time.Now().Add(d)
	for {
		_, err := r.ssh("true")
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("no ssh to %s: %v", r.ip, err)
		}
		time.Sleep(2 * time.Second)
	}
}

func (r *run) waitState(d time.Duration, what string, ok func(State) bool) error {
	end := time.Now().Add(d)
	var last error
	for time.Now().Before(end) {
		s, err := r.state()
		if err == nil && ok(s) {
			return nil
		}
		last = err
		time.Sleep(300 * time.Millisecond)
	}
	if last != nil {
		return fmt.Errorf("timed out waiting for %s: %v", what, last)
	}
	return fmt.Errorf("timed out waiting for %s", what)
}

func (r *run) state() (State, error) {
	out, err := r.ssh("look state")
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(out, &s); err != nil {
		return State{}, fmt.Errorf("look state: %v: %.200s", err, out)
	}
	return s, nil
}

// shot captures and checks one moment of the scenario.
func (r *run) shot(name string) {
	time.Sleep(150 * time.Millisecond) // let the renderers' frame timers fire
	sr := shotReport{n: len(r.shots) + 1, name: name}
	base := filepath.Join(r.dir, fmt.Sprintf("%02d-%s", sr.n, name))
	note := func(format string, a ...any) { sr.notes = append(sr.notes, fmt.Sprintf(format, a...)) }

	var hostImg image.Image
	if !*noHost {
		hp := base + ".host.png"
		if out, err := exec.Command("prlctl", "capture", *vm, "--file", hp).CombinedOutput(); err != nil {
			note("prlctl capture failed: %v %s", err, bytes.TrimSpace(out))
		} else if hostImg, err = readPNG(hp); err != nil {
			note("host capture unreadable: %v", err)
		} else {
			sr.files = append(sr.files, hp)
		}
	}
	var guestImg image.Image
	if out, err := r.ssh("look png"); err != nil {
		note("look png failed: %v", err)
	} else if guestImg, err = png.Decode(bytes.NewReader(out)); err != nil {
		note("look png: not a PNG (%v): %.120q", err, out)
	} else {
		os.WriteFile(base+".guest.png", out, 0o644)
		sr.files = append(sr.files, base+".guest.png")
	}
	st, stErr := r.state()
	if stErr != nil {
		note("look state failed: %v", stErr)
	} else {
		b, _ := json.MarshalIndent(st, "", " ")
		os.WriteFile(base+".state.json", b, 0o644)
		sr.files = append(sr.files, base+".state.json")
		note("scene: %v screen, workspace %d, %d windows, %d terminals, overlay %q", st.Size, st.Workspace, len(st.Windows), len(st.Terminals), st.Overlay)
		for _, t := range st.Terminals {
			w := st.Windows[t.Window]
			note("%s: window %q frame %v content %v, grid %dx%d of %dx%d px cells at %v, focused=%v", t.Name, w.Title, w.Frame, w.Content, t.Cols, t.Rows, t.CellW, t.CellH, t.Origin, w.Focused)
		}
	}

	fs := r.expect
	r.expect = nil
	frame := guestImg
	if frame == nil {
		frame = hostImg
	}
	if frame != nil {
		fs = append(fs, checkFrame(frame)...)
	}
	if guestImg != nil && stErr == nil {
		fs = append(fs, checkLayout(st)...)
		fs = append(fs, checkText(st, guestImg)...)
		fs = append(fs, checkBar(st, guestImg)...)
	}
	if guestImg != nil && hostImg != nil {
		pf, d := checkPresent(guestImg, hostImg, st.Bar)
		fs = append(fs, pf...)
		if share, box := diffStats(d); share > 0.002 {
			p := base + ".present-diff.png"
			writePNG(p, d)
			fs = append(fs, Finding{"present", fmt.Sprintf("%.1f%% of the screen differs between what the guest composed and what Parallels shows (magenta in %s)", 100*share, filepath.Base(p)), box})
		}
	}
	if guestImg != nil {
		gp := filepath.Join(*golden, r.name, name+".png")
		if *approve {
			os.MkdirAll(filepath.Dir(gp), 0o755)
			data, _ := os.ReadFile(base + ".guest.png")
			os.WriteFile(gp, data, 0o644)
			note("approved as %s", gp)
		} else if g, err := readPNG(gp); err == nil {
			if g.Bounds().Size() != guestImg.Bounds().Size() {
				fs = append(fs, Finding{"golden", fmt.Sprintf("golden %s is %v, frame %v", gp, g.Bounds().Size(), guestImg.Bounds().Size()), image.Rectangle{}})
			} else if d := diffImages(guestImg, g, st.Bar); d != nil {
				if share, box := diffStats(d); share > 0.001 {
					p := base + ".golden-diff.png"
					writePNG(p, d)
					fs = append(fs, Finding{"golden", fmt.Sprintf("%.2f%% of the screen changed from the approved %s (magenta in %s)", 100*share, gp, filepath.Base(p)), box})
				}
			}
		}
	}
	sortFindings(fs)
	src := guestImg
	if src == nil {
		src = hostImg
	}
	for i := range fs {
		if src != nil && !fs[i].Where.Empty() {
			p := fmt.Sprintf("%s.crop-%d.png", base, i+1)
			writePNG(p, crop(src, fs[i].Where, 24))
			fs[i].Detail += " → " + filepath.Base(p)
		}
	}
	sr.findings = fs
	r.total += len(fs)
	r.shots = append(r.shots, sr)
	r.logf("shot %s: %d findings", name, len(fs))
}

func (r *run) report(stepErr error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# pdlook: %s\n\n%s, VM %s at %s. ", r.name, time.Now().Format(time.DateTime), *vm, r.ip)
	fmt.Fprintf(&b, "%d shots, **%d findings**.\n\n", len(r.shots), r.total)
	if stepErr != nil {
		fmt.Fprintf(&b, "**Scenario stopped:** %v\n\n", stepErr)
	}
	if bad := panics(r.serLog.String()); len(bad) > 0 {
		fmt.Fprintf(&b, "**Serial console shows trouble:**\n\n```\n%s\n```\n\n", strings.Join(bad, "\n"))
		r.total += len(bad)
	}
	b.WriteString("Files are in this directory. Read the `.guest.png` (what godeep composed) and `.host.png` (what Parallels shows) of each shot; `.crop-N.png` zooms on finding N, `.state.json` is the scene godeep believes it drew (window rects, terminal cells).\n\n")
	for _, s := range r.shots {
		fmt.Fprintf(&b, "## %02d %s\n\n", s.n, s.name)
		for _, f := range s.files {
			fmt.Fprintf(&b, "- `%s`\n", filepath.Base(f))
		}
		for _, n := range s.notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
		if len(s.findings) == 0 {
			b.WriteString("\nNo findings.\n\n")
			continue
		}
		b.WriteString("\nFindings:\n\n")
		for i, f := range s.findings {
			fmt.Fprintf(&b, "%d. %s\n", i+1, f)
		}
		b.WriteString("\n")
	}
	p := filepath.Join(r.dir, "report.md")
	os.WriteFile(p, []byte(b.String()), 0o644)
	return p
}

var troubleRE = regexp.MustCompile(`(?i)(panic:|fatal error:|unexpected fault|goroutine \d+ \[running\]|SError|ESR=)`)

func panics(log string) []string {
	var out []string
	for _, l := range strings.Split(log, "\n") {
		if troubleRE.MatchString(l) {
			out = append(out, strings.TrimSpace(l))
			if len(out) == 20 {
				break
			}
		}
	}
	return out
}

// --- ssh, serial, Parallels -------------------------------------------------

func (r *run) ssh(cmd string) ([]byte, error) {
	var out, errb bytes.Buffer
	var err error
	for try := 0; try < 3; try++ {
		out.Reset()
		errb.Reset()
		c := exec.Command("ssh", "-i", *sshKey, "-o", "UserKnownHostsFile="+*knownH, "-o", "StrictHostKeyChecking=no",
			"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "LogLevel=ERROR", "root@"+r.ip, cmd)
		c.Stdout, c.Stderr = &out, &errb
		if err = c.Run(); err == nil {
			return out.Bytes(), nil
		}
		if _, ok := err.(*exec.ExitError); ok && !strings.Contains(errb.String(), "Connection") {
			break // the command failed: don't retry
		}
		time.Sleep(time.Second)
	}
	return out.Bytes(), fmt.Errorf("ssh %q: %v: %s%s", cmd, err, bytes.TrimSpace(errb.Bytes()), bytes.TrimSpace(out.Bytes()))
}

// shQuote quotes s for godeep's shell (POSIX single quotes).
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (r *run) openSerial() {
	c, err := net.DialTimeout("unix", *sock, 2*time.Second)
	if err != nil {
		r.logf("serial: %v (serial: steps will fail, no serial.log)", err)
		return
	}
	r.serial = c
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := c.Read(buf)
			r.serialMu.Lock()
			r.serLog.Write(bytes.ReplaceAll(buf[:n], []byte("\r"), nil))
			r.serialMu.Unlock()
			if err != nil {
				return
			}
		}
	}()
}

func (r *run) serialSend(line string) error {
	if r.serial == nil {
		return fmt.Errorf("no serial console at %s", *sock)
	}
	_, err := fmt.Fprintf(r.serial, "%s\r", line)
	time.Sleep(300 * time.Millisecond)
	return err
}

func (r *run) closeSerial() {
	if r.serial == nil {
		return
	}
	time.Sleep(200 * time.Millisecond)
	r.serial.Close()
	r.serialMu.Lock()
	os.WriteFile(filepath.Join(r.dir, "serial.log"), r.serLog.Bytes(), 0o644)
	r.serialMu.Unlock()
}

// vmIP is the newest DHCP lease for the VM's MAC (as the Makefile's PD_IP).
func vmIP(name string) (string, error) {
	out, err := exec.Command("prlctl", "list", "-i", name).Output()
	if err != nil {
		return "", fmt.Errorf("prlctl list -i %s: %v", name, err)
	}
	m := regexp.MustCompile(`net0 .*mac=([0-9A-Fa-f]+)`).FindSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("%s: no net0 MAC", name)
	}
	mac := strings.ToLower(string(m[1]))
	leases, err := os.ReadFile("/Library/Preferences/Parallels/parallels_dhcp_leases")
	if err != nil {
		return "", err
	}
	ip := ""
	for _, l := range strings.Split(string(leases), "\n") {
		if strings.Contains(strings.ToLower(l), mac) {
			ip, _, _ = strings.Cut(l, "=")
		}
	}
	if ip == "" {
		return "", fmt.Errorf("no DHCP lease for %s (%s)", name, mac)
	}
	return ip, nil
}

// --- images ------------------------------------------------------------------

func readPNG(p string) (image.Image, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func writePNG(p string, img image.Image) {
	f, err := os.Create(p)
	if err != nil {
		return
	}
	defer f.Close()
	png.Encode(f, img)
}

// crop returns r (plus margin) of img, at least 64 px, at most 1200 wide.
func crop(img image.Image, r image.Rectangle, margin int) image.Image {
	r = r.Inset(-margin).Intersect(img.Bounds())
	if r.Dx() > 1200 {
		r.Max.X = r.Min.X + 1200
	}
	if r.Dy() > 900 {
		r.Max.Y = r.Min.Y + 900
	}
	out := image.NewRGBA(image.Rectangle{Max: r.Size()})
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			out.SetRGBA(x, y, rgba(img, r.Min.X+x, r.Min.Y+y))
		}
	}
	return out
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "pdlook:", err)
	os.Exit(2)
}

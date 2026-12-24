//go:build !godeep

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"godeep/pkg/gooutside"
)

const (
	volume = "/Volumes/GODEEPDATA/godeep"
	logOn  = "/ram/gomium-log.txt" // Gomium's debug log on the Mac
	// A shot is 1280 pixels wide, the Mac's screen 3456.
	shotScale = 2.7
)

type mac struct{ addr string }

// with runs f on a connection of its own, for at most limit.
func (m *mac) with(ctx context.Context, limit time.Duration, f func(context.Context, *gooutside.Client) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	pc, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return err
	}
	defer pc.Close()
	cl, err := gooutside.Dial(ctx, pc, m.addr)
	if err != nil {
		return fmt.Errorf("%s: %w", m.addr, err)
	}
	defer cl.Close()
	return f(ctx, cl)
}

func (m *mac) execFor(ctx context.Context, limit time.Duration, cmd string) (out []byte, err error) {
	err = m.with(ctx, limit, func(ctx context.Context, cl *gooutside.Client) error {
		out, err = cl.Exec(ctx, cmd)
		return err
	})
	if err == nil {
		if i := bytes.LastIndex(out, []byte("error: exit status ")); i >= 0 && i > len(out)-30 {
			err = fmt.Errorf("on the Mac, %.60q: %s", cmd, bytes.TrimSpace(out[i:]))
		}
	}
	return out, err
}

func (m *mac) exec(ctx context.Context, cmd string) ([]byte, error) {
	return m.execFor(ctx, time.Minute, cmd)
}

func (m *mac) query(ctx context.Context, q string) (string, error) {
	out, err := m.exec(ctx, `settings sql "`+q+`"`)
	l := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2) // the first line has the columns' names
	if err != nil || len(l) < 2 {
		return "", err
	}
	return l[1], nil
}

func (m *mac) version(ctx context.Context) (string, error) {
	out, err := m.exec(ctx, "dmesg")
	if err != nil {
		return "", err
	}
	if v := regexp.MustCompile(`godeep [0-9.]+ ([0-9a-f]{8})`).FindSubmatch(out); v != nil {
		return string(v[1]), nil
	}
	return "", errors.New("the kernel log doesn't name the commit")
}

// use is what tells whether someone has used the Mac: it differs afterwards.
func (m *mac) use(ctx context.Context) (string, error) {
	state, err := m.exec(ctx, "look state")
	if err != nil {
		return "", err
	}
	pages, err := m.query(ctx, "select max(visited_at), count(*) from web_history")
	if err != nil {
		return "", err
	}
	cookies, err := m.query(ctx, "select max(created_ms), count(*) from web_cookies")
	return usedState(string(state)) + pages + cookies, err
}

// idle returns once nobody has used the Mac for d.
func (m *mac) idle(ctx context.Context, d time.Duration) error {
	last, since, wrong := "", time.Now(), 0
	for {
		s, err := m.use(ctx)
		switch {
		case err != nil:
			if wrong++; wrong > 5 {
				return err
			}
			last = "" // what happened meanwhile isn't known
		case s != last:
			now := time.Now()
			last, since, wrong = s, lastSeen().since(s, now), 0
			say("used, or first look; unused for %v", now.Sub(since).Round(time.Second))
		}
		if err == nil {
			seen{State: s, Since: since, At: time.Now()}.keep()
		}
		if err == nil && time.Since(since) >= d {
			say("unused for %v", d)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(15*time.Second, max(time.Second, d/4))):
		}
	}
}

func (m *mac) status(ctx context.Context) error {
	v, err := m.version(ctx)
	if err != nil {
		return err
	}
	up, _ := m.exec(ctx, "uptime")
	say("the Mac runs %s, %s", v, strings.TrimSpace(string(up)))
	state, err := m.exec(ctx, "look state")
	if err != nil {
		return err
	}
	say("windows, the front one last: %q", titles(string(state)))
	pages, err := m.query(ctx, "select time(visited_at-18000,'unixepoch') t, substr(url,1,instr(url||'?','?')-1) u from web_history order by visited_at desc limit 4")
	if err != nil {
		return err
	}
	fmt.Println(pages)
	a, err := m.use(ctx)
	if err != nil {
		return err
	}
	time.Sleep(5 * time.Second)
	b, err := m.use(ctx)
	if err != nil {
		return err
	}
	say("used in the last 5 s: %v", a != b)
	return nil
}

func (m *mac) shot(ctx context.Context, path string) error {
	var pic []byte
	err := m.with(ctx, 30*time.Second, func(ctx context.Context, cl *gooutside.Client) (err error) {
		pic, err = cl.Frame(ctx)
		return err
	})
	if err != nil {
		return err
	}
	if len(pic) == 0 {
		return errors.New("empty picture")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, pic, 0o644); err != nil {
		return err
	}
	say("picture: %s", path)
	return nil
}

func (m *mac) backup(ctx context.Context, name string) error {
	dir := filepath.Join("bin", "deploy", "backup-"+clean(name))
	file := filepath.Join(dir, "godeep.db")
	if _, err := os.Stat(file); err == nil {
		return fmt.Errorf("%s exists already", file)
	}
	db, err := m.execFor(ctx, 5*time.Minute, "cat "+volume+"/godeep.db")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file, db, 0o600); err != nil {
		return err
	}
	found, err := checkDB(file)
	if err != nil {
		return fmt.Errorf("the backup is no good: %w", err)
	}
	say("backup: %s, %d MB, %s", file, len(db)>>20, found)
	return nil
}

func checkDB(file string) (string, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(file)+"?immutable=1&mode=ro")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var ok string
	if err := db.QueryRow("pragma quick_check").Scan(&ok); err != nil {
		return "", err
	}
	if ok != "ok" {
		return "", errors.New(ok)
	}
	found := "reads well"
	for _, t := range []string{"web_cookies", "web_history", "web_bookmarks", "settings"} {
		n := 0
		if err := db.QueryRow("select count(*) from " + t).Scan(&n); err != nil {
			return "", err
		}
		found += fmt.Sprintf(", %s %d", t, n)
	}
	return found, nil
}

// free waits until the Mac may be restarted.
func (m *mac) free(ctx context.Context, unused time.Duration, now string) error {
	if now != "" {
		say("at once, because the owner said: %q", now)
		return nil
	}
	if unused < 15*time.Minute {
		return errors.New("a restart needs 15 unused minutes, or -now with the owner's own words")
	}
	return m.idle(ctx, unused)
}

func (m *mac) install(ctx context.Context, commit, name string, unused time.Duration, now string) error {
	if name == "" {
		return errors.New("install: -backup NAME is missing")
	}
	full, err := git(ctx, "rev-parse", "--verify", commit+"^{commit}")
	if err != nil {
		return err
	}
	short := full[:8]
	img, err := os.ReadFile(image(short))
	if err != nil {
		return err
	}
	if !bytes.Contains(img, []byte(short)) {
		return fmt.Errorf("%s isn't of commit %s", image(short), short)
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	if _, err := w.Write(img); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := m.free(ctx, unused, now); err != nil {
		return err
	}
	if err := m.backup(ctx, name); err != nil {
		return err
	}
	if now == "" { // someone may have come back meanwhile
		if err := m.idle(ctx, 20*time.Second); err != nil {
			return err
		}
	}
	put := func(path string, b []byte) error {
		return m.with(ctx, 5*time.Minute, func(ctx context.Context, cl *gooutside.Client) error {
			return cl.Put(ctx, "GODEEPDATA:godeep/"+path, bytes.NewReader(b), int64(len(b)))
		})
	}
	if err := put("try/Image.gz", z.Bytes()); err != nil {
		return err
	}
	back, err := m.execFor(ctx, 5*time.Minute, "cat "+volume+"/try/Image.gz")
	if err != nil {
		return err
	}
	if !bytes.Equal(back, z.Bytes()) {
		return errors.New("the image on the Mac isn't the one that was sent; nothing was restarted")
	}
	if err := put("try_once", []byte("part=GODEEPDATA\nimage=godeep/try/Image.gz\n")); err != nil {
		return err
	}
	say("%s is on the Mac for one start", short)
	if err := m.reboot(ctx); err != nil {
		return err
	}
	v, err := m.version(ctx)
	if err != nil {
		return err
	}
	if v != short {
		return fmt.Errorf("the Mac runs %s, not %s", v, short)
	}
	n, err := m.query(ctx, "select (select count(*) from web_cookies), (select count(*) from web_history), (select count(*) from web_bookmarks)")
	if err != nil {
		return err
	}
	say("the Mac runs %s; cookies, history, bookmarks: %s", v, strings.Join(strings.Fields(n), " "))
	return m.shot(ctx, filepath.Join("bin", "deploy", "look", short+"-desktop.jpg"))
}

func (m *mac) restart(ctx context.Context, unused time.Duration, now string) error {
	if err := m.free(ctx, unused, now); err != nil {
		return err
	}
	if err := m.reboot(ctx); err != nil {
		return err
	}
	return m.status(ctx)
}

// reboot saves the kernel log, restarts the Mac and waits until it answers.
func (m *mac) reboot(ctx context.Context) error {
	dir := filepath.Join("bin", "deploy", "look")
	keep := func(when string) error {
		out, err := m.exec(ctx, "dmesg")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "dmesg-"+time.Now().Format("0102-150405")+"-"+when+".txt"), out, 0o644)
	}
	if err := keep("before"); err != nil {
		return err
	}
	say("restart")
	_ = m.with(ctx, 15*time.Second, func(ctx context.Context, cl *gooutside.Client) error {
		cl.Reboot(ctx)
		return nil
	})
	time.Sleep(20 * time.Second)
	for wait := 5 * time.Second; ; wait *= 2 {
		out, err := m.execFor(ctx, 15*time.Second, "uptime")
		if err == nil {
			say("back: %s", strings.TrimSpace(string(out)))
			break
		}
		if wait > 40*time.Second {
			return fmt.Errorf("the Mac doesn't answer after the restart: %w", err)
		}
		time.Sleep(wait)
	}
	time.Sleep(8 * time.Second) // the desktop
	return keep("after")
}

// gomium opens a window from a terminal of the desktop, as a person would.
// Gomium tells pages for a minute that a program did it.
func (m *mac) gomium(ctx context.Context, mode, url string, quiet time.Duration) error {
	if !regexp.MustCompile(`^[a-z0-9]+$`).MatchString(mode) {
		return fmt.Errorf("mode %q", mode)
	}
	if strings.ContainsAny(url, " \"'`$;|&<>\\") {
		return fmt.Errorf("address %q has characters that a shell reads", url)
	}
	if err := m.turn(ctx, quiet); err != nil {
		return err
	}
	state, err := m.exec(ctx, "look state")
	if err != nil {
		return err
	}
	if !inTerminal(string(state)) {
		if err := m.step(ctx, "key:super+enter"); err != nil {
			return err
		}
		time.Sleep(2 * time.Second)
	}
	if err := m.step(ctx, "type:"+strings.TrimSpace("gomium --mode="+mode+" --debug-log="+logOn+" "+url)+`\n`); err != nil {
		return err
	}
	time.Sleep(4 * time.Second)
	out, err := m.exec(ctx, "cat "+logOn)
	if err != nil {
		return err
	}
	say("%.120s", strings.SplitN(string(out), "\n", 2)[0])
	say("pages are told until %s that a program drives Gomium", time.Now().Add(time.Minute).Format("15:04:05"))
	if err := m.mine(ctx); err != nil {
		return err
	}
	return m.shot(ctx, filepath.Join("bin", "deploy", "look", "gomium.jpg"))
}

// do gives the desktop input, if nobody uses the Mac.
func (m *mac) do(ctx context.Context, steps []string, quiet time.Duration) error {
	if err := m.turn(ctx, quiet); err != nil {
		return err
	}
	for _, s := range steps {
		if err := m.step(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return m.mine(ctx)
}

func (m *mac) step(ctx context.Context, s string) error {
	kind, arg, _ := strings.Cut(s, ":")
	switch kind {
	case "key":
		if !regexp.MustCompile(`^[A-Za-z0-9+\[\]=,./\\-]+$`).MatchString(arg) {
			return errors.New("not a key")
		}
		_, err := m.exec(ctx, "look key "+arg)
		return err
	case "type":
		if strings.ContainsAny(arg, `"`) {
			return errors.New("no double quotes")
		}
		state, err := m.exec(ctx, "look state")
		if err != nil {
			return err
		}
		if !inTerminal(string(state)) {
			return fmt.Errorf("the front window is no terminal: %q", titles(string(state)))
		}
		_, err = m.exec(ctx, `look type "`+arg+`"`)
		return err
	case "click":
		l := strings.Split(arg, ",")
		if len(l) != 2 && len(l) != 3 {
			return errors.New("want X,Y or X,Y,BUTTON")
		}
		x, err1 := strconv.ParseFloat(l[0], 64)
		y, err2 := strconv.ParseFloat(l[1], 64)
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		cmd := fmt.Sprintf("look click %d %d", int(x*shotScale), int(y*shotScale))
		if len(l) == 3 {
			b, err := strconv.Atoi(l[2])
			if err != nil {
				return err
			}
			cmd += fmt.Sprintf(" %d", b)
		}
		_, err := m.exec(ctx, cmd)
		return err
	case "wait":
		d, err := time.ParseDuration(arg)
		if err != nil {
			return err
		}
		time.Sleep(min(d, 5*time.Minute))
		return nil
	case "shot":
		return m.shot(ctx, filepath.Join("bin", "deploy", "look", clean(arg)+".jpg"))
	}
	return errors.New("want key:, type:, click:, wait: or shot:")
}

// watch waits for a page that is opened from now on and has one of the parts
// in its address. It only reads.
func (m *mac) watch(ctx context.Context, parts []string) error {
	start, err := m.query(ctx, "select coalesce(max(visited_at),0) from web_history")
	if err != nil {
		return err
	}
	start = strings.TrimSpace(start)
	for {
		l, err := m.query(ctx, "select time(visited_at-18000,'unixepoch'), substr(url,1,instr(url||'?','?')-1) from web_history where visited_at > "+start+" order by visited_at")
		if err == nil {
			for _, p := range parts {
				if strings.Contains(l, p) {
					say("new pages:\n%s", l)
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

// wasmstop tries whether the kernel can end endless WebAssembly on the Mac, and
// turns that off if it can't.
func (m *mac) wasmstop(ctx context.Context) error {
	out, err := m.execFor(ctx, 90*time.Second, "wasmstop test")
	fmt.Println(strings.TrimSpace(string(out)))
	if err == nil && strings.Contains(string(out), "wasmstop: PASS") {
		return nil
	}
	off, offErr := m.exec(ctx, "wasmstop off")
	fmt.Println(strings.TrimSpace(string(off)))
	return errors.Join(fmt.Errorf("wasmstop doesn't pass: %v", err), offErr)
}

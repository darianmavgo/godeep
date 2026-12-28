package sh

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"godeep/drivers/apple/macaudio"
	"godeep/kernel/proc"
	"godeep/kernel/wm"
	"github.com/darianmavgo/puremedia/speech"
)

// The narrator is godeep's VoiceOver: while it is on (Cmd+F5) it speaks the
// window that gets the focus, notifications, menus as they open, and what
// a terminal prints once it is done printing. Ctrl silences it.

func init() {
	builtins["speak"] = builtin{"speak TEXT...: say it on the speakers", speakCmd}
	builtins["narrator"] = builtin{"narrator [on | off | RATE]: speak windows, notifications, menus and terminal output (Cmd+F5); RATE is words a minute, 80 to 400", narratorCmd}
}

// speakText plays text and returns when it has been said.
func speakText(ctx context.Context, env Env, text string, rate int) error {
	next := speech.Speak(text, macaudio.SampleRate, rate)
	return playSamples(ctx, env, session, func() (float64, float64, bool) {
		v, ok := next()
		return v, v, ok
	})
}

func speakCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: speak TEXT...")
	}
	n, _ := changePref(ctx, env, "narrator", defNarrator, nil)
	return speakText(ctx, env, strings.Join(args, " "), n.Rate)
}

func narratorCmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	var change func(*narratorPref) error
	if len(args) > 0 {
		change = func(n *narratorPref) error {
			switch args[0] {
			case "on", "off":
				n.On = args[0] == "on"
				return nil
			}
			r, err := strconv.Atoi(args[0])
			if err != nil || r < 80 || r > 400 {
				return errors.New("usage: narrator [on | off | RATE (80-400)]")
			}
			n.Rate = r
			return nil
		}
	}
	n, err := changePref(ctx, env, "narrator", defNarrator, change)
	if err == nil {
		state := "off"
		if n.On {
			state = "on"
		}
		fmt.Fprintf(env.out(), "narrator %s, %d words a minute\n", state, n.Rate)
	}
	return err
}

// narrator speaks one thing at a time; something new cuts off the old.
type narrator struct {
	dk    *desktop
	say1  chan string // "" silences
	rate  chan int
	on    atomic.Bool
	term  *terminal
	told  string // the terminal's text already spoken
	seen  string // at the last look
	still int
}

func newNarrator(dk *desktop) *narrator {
	return &narrator{dk: dk, say1: make(chan string, 1), rate: make(chan int, 1)}
}

func (n *narrator) set(p narratorPref) {
	n.on.Store(p.On)
	select {
	case <-n.rate:
	default:
	}
	n.rate <- p.Rate
	if !p.On {
		n.silence()
	}
}

func (n *narrator) put(s string) {
	for {
		select {
		case n.say1 <- s:
			return
		default:
		}
		select { // the newest wins
		case <-n.say1:
		default:
		}
	}
}

// say speaks s if the narrator is on.
func (n *narrator) say(s string) {
	if n.on.Load() && strings.TrimSpace(s) != "" {
		n.put(s)
	}
}

func (n *narrator) silence() { n.put("") }

func (n *narrator) announce(on bool) {
	if on {
		n.put("Narrator on")
	} else {
		n.put("Narrator off")
	}
}

// run speaks until ctx ends.
func (n *narrator) run(ctx context.Context) {
	rate := defNarrator.Rate
	stop := func() {}
	defer func() { stop() }()
	for {
		select {
		case rate = <-n.rate:
		case s := <-n.say1:
			stop()
			if s == "" {
				stop = func() {}
				continue
			}
			sctx, cancel := context.WithCancel(ctx)
			ended := make(chan struct{})
			r := rate
			if !n.dk.parent.Go(func(context.Context) {
				defer close(ended)
				_ = speakText(sctx, n.dk.env, s, r) // a machine without a speaker says nothing
			}) {
				close(ended)
			}
			stop = func() { cancel(); <-ended }
		case <-ctx.Done():
			return
		}
	}
}

// follow speaks what the focused terminal printed, once it has been still
// for a look or two. The housekeeper calls it about once a second.
func (n *narrator) follow(dk *desktop, w *wm.Window) {
	dk.mu.Lock()
	t := dk.terms[w]
	dk.mu.Unlock()
	if t == nil {
		n.term = nil
		return
	}
	text := t.screen.Text()
	if t != n.term {
		n.term, n.told, n.seen = t, text, text
		return
	}
	if text != n.seen {
		n.seen, n.still = text, 0
		return
	}
	if n.still++; n.still != 1 || text == n.told {
		return
	}
	n.say(printed(n.told, text))
	n.told = text
}

// printed is what is new on a screen that went from before to after: the
// lines at the end that weren't there, at most the last few.
func printed(before, after string) string {
	old := map[string]int{}
	for _, l := range strings.Split(before, "\n") {
		old[strings.TrimSpace(l)]++
	}
	var fresh []string
	for _, l := range strings.Split(after, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l == strings.TrimSpace(prompt) {
			continue
		}
		if old[l] > 0 {
			old[l]--
			continue
		}
		fresh = append(fresh, l)
	}
	if n := len(fresh); n > 6 {
		fresh = append([]string{fmt.Sprintf("%d lines", n)}, fresh[n-5:]...)
	}
	s := strings.Join(fresh, ". ")
	if len(s) > 500 {
		s = strings.ToValidUTF8(s[:500], "")
	}
	return s
}

// spokenTitle is a window's title without its decoration: "term3 · top" is
// "top".
func spokenTitle(t string) string {
	if _, rest, ok := strings.Cut(t, " · "); ok {
		if rest == "sh" {
			return "Terminal"
		}
		return rest
	}
	return t
}

// spokenMenu is a menu as it is read out when it opens.
func spokenMenu(title string, lines []string) string {
	out := []string{title}
	for _, l := range lines {
		if l = strings.TrimSpace(strings.ReplaceAll(l, "\t", ", ")); l != "" {
			out = append(out, l)
		}
		if len(out) == 6 {
			break
		}
	}
	return strings.Join(out, ". ") + "."
}

// overlay opens or refreshes a menu no line of which is clickable; the
// narrator reads one that opens.
func (dk *desktop) overlay(ctx context.Context, title string, lines []string) error {
	return dk.showMenu(ctx, "", title, lines, nil)
}

// menu is overlay with lines a click does something on: they are tinted
// under the pointer.
func (dk *desktop) menu(ctx context.Context, title string, lines []string, clickable func(string) bool) error {
	hot := make([]bool, len(lines))
	for i, l := range lines {
		hot[i] = clickable(l)
	}
	return dk.showMenu(ctx, "", title, lines, hot)
}

func everyLine(l string) bool { return strings.TrimSpace(l) != "" }

// pillMenu is the menu of something in the bar.
func (dk *desktop) pillMenu(ctx context.Context, tray *trayState, id string, lines []string) error {
	_, acts := dk.radioMenu(tray, id)
	return dk.showMenu(ctx, "pill "+id, pillTitle(id), lines, pillHot(id, lines, acts))
}

// pillHot is which lines of a bar menu do something; acts: the Wi-Fi or
// Bluetooth menu's actions.
func pillHot(id string, lines, acts []string) []bool {
	hot := make([]bool, len(lines))
	notes := false // past the notifications' heading: each opens what it is about
	for i, l := range lines {
		if acts != nil {
			hot[i] = i < len(acts) && acts[i] != ""
			continue
		}
		hot[i] = notes || trayAction(id, l) != ""
		notes = notes || l == "Notifications"
	}
	return hot
}

func (dk *desktop) showMenu(ctx context.Context, anchor, title string, lines []string, hot []bool) error {
	if title != dk.menuTitle {
		dk.menuTitle = title
		dk.house.voice.say(spokenMenu(title, lines))
	}
	return dk.m.SetMenuAt(ctx, anchor, title, lines, hot)
}

func (dk *desktop) clearOverlay(ctx context.Context) error {
	dk.menuTitle = ""
	return dk.m.ClearOverlay(ctx)
}

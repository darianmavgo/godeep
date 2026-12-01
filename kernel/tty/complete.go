package tty

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"
)

// Completer completes the word before the cursor when Tab is typed.
// Complete gets the line up to the cursor and returns where the word being
// completed starts in it and the whole words it could become (a directory
// ends in "/", so completion goes on inside it). Prompt is what the line is
// typed after: a list of candidates is printed on lines of its own, then
// the prompt and the line again.
type Completer interface {
	Complete(ctx context.Context, before string) (start int, candidates []string)
	Prompt() string
}

// completeWait bounds a completion: it runs on the goroutine that reads the
// keyboard, so a slow filesystem must not hold up ^C for long.
const completeWait = 2 * time.Second

// maxListed is how many candidates a Tab prints at most.
const maxListed = 200

type completerRef struct{ c Completer }

// SetCompleter sets what Tab completes with (nil: Tab does nothing) and
// returns the one it replaces, for a nested shell to put back.
func (t *TTY) SetCompleter(c Completer) Completer {
	old := t.comp.Swap(&completerRef{c})
	if old == nil {
		return nil
	}
	return old.c
}

// complete handles Tab: one candidate is filled in (and a space after it,
// unless it is a directory); several fill in what they share, and if they
// share nothing more than was typed, are listed.
func (e *editor) complete() {
	ref := e.t.comp.Load()
	if ref == nil || ref.c == nil {
		return
	}
	before := string(e.line[:e.pos])
	ctx, cancel := context.WithTimeout(context.Background(), completeWait)
	start, cands := ref.c.Complete(ctx, before)
	cancel()
	if len(cands) == 0 || start < 0 || start > len(before) {
		return
	}
	word := before[start:]
	common := cands[0]
	for _, c := range cands[1:] {
		common = commonPrefix(common, c)
	}
	add := ""
	if len(common) > len(word) && strings.HasPrefix(common, word) {
		add = common[len(word):]
	}
	if len(cands) == 1 && strings.HasPrefix(cands[0], word) {
		add = cands[0][len(word):]
		if !strings.HasSuffix(cands[0], "/") && !strings.HasSuffix(cands[0], ":") &&
			(e.pos == len(e.line) || e.line[e.pos] != ' ') {
			add += " "
		}
	}
	if add != "" {
		for i := 0; i < len(add); i++ {
			e.insert(add[i])
		}
		return
	}
	if len(cands) < 2 {
		return
	}
	e.list(cands, ref.c.Prompt())
}

// list prints candidates in columns under the line, then the prompt and
// the line again with the cursor where it was.
func (e *editor) list(cands []string, prompt string) {
	more := 0
	if len(cands) > maxListed {
		more = len(cands) - maxListed
		cands = cands[:maxListed]
	}
	colw := 0 // a column: the longest name and two spaces
	for _, c := range cands {
		colw = max(colw, utf8.RuneCountInString(lastPart(c)))
	}
	colw += 2
	width, _ := e.t.Size()
	if width <= 0 {
		width = 80
	}
	per := max(1, width/colw)
	rows := (len(cands) + per - 1) / per
	var b strings.Builder
	b.WriteString("\n")
	for r := range rows {
		for c := range per {
			i := c*rows + r
			if i >= len(cands) {
				break
			}
			s := lastPart(cands[i])
			b.WriteString(s)
			if c < per-1 && (c+1)*rows+r < len(cands) {
				b.WriteString(strings.Repeat(" ", colw-utf8.RuneCountInString(s)))
			}
		}
		b.WriteString("\n")
	}
	if more > 0 {
		b.WriteString("... and " + itoa(more) + " more\n")
	}
	b.WriteString(prompt)
	b.WriteString(string(e.line))
	e.out(b.String())
	e.back(cols(e.line[e.pos:]))
}

// lastPart is a candidate as listed: a path's last element (with its
// trailing "/"), like a shell lists file names.
func lastPart(s string) string {
	t := strings.TrimSuffix(s, "/")
	if i := strings.LastIndexAny(t, "/:"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func commonPrefix(a, b string) string {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return a[:n]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}

// clearScreen clears the screen (^L) and shows the prompt and the line
// again at the top, the cursor where it was.
func (e *editor) clearScreen() {
	prompt := ""
	if ref := e.t.comp.Load(); ref != nil && ref.c != nil {
		prompt = ref.c.Prompt()
	}
	e.out("\x1b[H\x1b[2J" + prompt + string(e.line))
	e.back(cols(e.line[e.pos:]))
}

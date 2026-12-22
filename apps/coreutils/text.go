package coreutils

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
)

// exitStatusErr carries a silent process exit code (e.g. grep's no-match 1).
type exitStatusErr int

func (e exitStatusErr) Error() string   { return fmt.Sprintf("exit status %d", int(e)) }
func (e exitStatusErr) ExitStatus() int { return int(e) }

// Text filters: they read stdin (a pipe, a < file, or the terminal until
// ^D) and write stdout, so they compose: ps | grep sh | wc -l.

func init() {
	prog.Register(prog.Program{Name: "grep", Usage: "grep [-EFivnclqhH] [-e PAT] [PAT] [FILE...]: lines that match", Main: grep})
	prog.Register(prog.Program{Name: "wc", Usage: "wc [-l]: count lines, words, bytes of stdin", Main: wc})
	prog.Register(prog.Program{Name: "head", Usage: "head [-n N | -N]: the first N lines of stdin (10)", Main: head})
	prog.Register(prog.Program{Name: "tail", Usage: "tail [-n N | -N]: the last N lines of stdin (10)", Main: tail})
	prog.Register(prog.Program{Name: "sort", Usage: "sort [-r] [-n]: sort the lines of stdin", Main: sortProg})
	prog.Register(prog.Program{Name: "yes", Usage: "yes [TEXT]: print TEXT (y) forever, until the reader stops", Main: yes})
}

// lines calls fn for each line of r (without its newline) until fn returns
// false, ctx is done or input ends.
func lines(ctx context.Context, r io.Reader, fn func(string) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !fn(sc.Text()) {
			return nil
		}
	}
	return sc.Err()
}

func openVFSFile(ctx context.Context, dir, name string) (fs.File, error) {
	ns, ok := vfs.FromContext(ctx)
	if !ok || ns == nil {
		return nil, fmt.Errorf("%s: no filesystems", name)
	}
	target := strings.ReplaceAll(name, "\\", "/")
	if !strings.HasPrefix(target, "/") && !strings.Contains(target, ":") {
		base := strings.ReplaceAll(dir, "\\", "/")
		if base == "" {
			base = "/"
		}
		target = path.Join(base, target)
	}
	vol, rel, err := ns.Resolve(ctx, target)
	if err != nil {
		return nil, err
	}
	return vol.Open(rel)
}

func grep(ctx context.Context, p *proc.Proc) error {
	var invert, fold, count, lineNum, listFiles, quiet, fixed, forceFile, noFile bool
	var patterns []string
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch c := arg[i]; c {
			case 'E':
				fixed = false // Go's regexp is already extended (RE2)
			case 'F':
				fixed = true
			case 'v':
				invert = true
			case 'i':
				fold = true
			case 'c':
				count = true
			case 'n':
				lineNum = true
			case 'l':
				listFiles = true
			case 'q':
				quiet = true
			case 'H':
				forceFile = true
				noFile = false
			case 'h':
				noFile = true
				forceFile = false
			case 'e':
				if i+1 < len(arg) {
					patterns = append(patterns, arg[i+1:])
					i = len(arg)
				} else if len(args) > 0 {
					patterns = append(patterns, args[0])
					args = args[1:]
				} else {
					return errors.New("option -e requires an argument")
				}
			default:
				return fmt.Errorf("unknown flag -%c", c)
			}
		}
	}
	if len(patterns) == 0 {
		if len(args) == 0 {
			return errors.New("usage: grep [-EFivnclqhH] [-e PAT] [PAT] [FILE...]")
		}
		patterns = append(patterns, args[0])
		args = args[1:]
	}
	files := args

	if fixed {
		for i, pat := range patterns {
			patterns[i] = regexp.QuoteMeta(pat)
		}
	}
	var pat string
	if len(patterns) == 1 {
		pat = patterns[0]
	} else {
		wrapped := make([]string, len(patterns))
		for i, p := range patterns {
			wrapped[i] = "(?:" + p + ")"
		}
		pat = strings.Join(wrapped, "|")
	}
	if fold {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return err
	}

	showFile := len(files) > 1
	if forceFile {
		showFile = true
	}
	if noFile {
		showFile = false
	}

	w := bufio.NewWriter(p.Stdout)
	scanOne := func(r io.Reader, label string) (int, error) {
		n := 0
		lineNo := 0
		var werr error // the reader went away: stop (don't read stdin forever)
		err := lines(ctx, r, func(l string) bool {
			lineNo++
			if re.MatchString(l) != invert {
				n++
				if quiet {
					return false
				}
				if listFiles {
					w.WriteString(label)
					werr = w.WriteByte('\n')
					return false
				}
				if !count {
					if showFile {
						w.WriteString(label)
						w.WriteByte(':')
					}
					if lineNum {
						w.WriteString(strconv.Itoa(lineNo))
						w.WriteByte(':')
					}
					w.WriteString(l)
					if werr = w.WriteByte('\n'); werr != nil {
						return false
					}
				}
			}
			return true
		})
		if werr != nil {
			return n, werr
		}
		if err != nil {
			return n, err
		}
		if count && !quiet && !listFiles {
			if showFile {
				fmt.Fprintf(w, "%s:%d\n", label, n)
			} else {
				fmt.Fprintln(w, n)
			}
		}
		return n, nil
	}

	totalMatched := 0
	if len(files) == 0 {
		n, err := scanOne(p.Stdin, "(standard input)")
		totalMatched += n
		if ferr := w.Flush(); err == nil {
			err = ferr
		}
		if err != nil {
			return err
		}
		if totalMatched == 0 {
			return exitStatusErr(1)
		}
		return nil
	}

	var firstErr error
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			firstErr = err
			break
		}
		if f == "-" {
			n, err := scanOne(p.Stdin, "(standard input)")
			totalMatched += n
			if err != nil && firstErr == nil {
				firstErr = err
			}
		} else {
			fp, err := openVFSFile(ctx, p.Dir, f)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			n, serr := scanOne(fp, f)
			_ = fp.Close()
			totalMatched += n
			if serr != nil && firstErr == nil {
				firstErr = serr
			}
		}
		if quiet && totalMatched > 0 {
			break
		}
	}
	if ferr := w.Flush(); firstErr == nil {
		firstErr = ferr
	}
	if firstErr != nil {
		return firstErr
	}
	if totalMatched == 0 {
		return exitStatusErr(1)
	}
	return nil
}

func wc(ctx context.Context, p *proc.Proc) error {
	onlyLines := len(p.Args) == 1 && p.Args[0] == "-l"
	if len(p.Args) > 0 && !onlyLines {
		return errors.New("usage: wc [-l]")
	}
	var nl, nw, nb int
	buf := make([]byte, 32<<10)
	inWord := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := p.Stdin.Read(buf)
		for _, c := range buf[:n] {
			nb++
			if c == '\n' {
				nl++
			}
			space := c == ' ' || c == '\n' || c == '\t' || c == '\r'
			if !space && !inWord {
				nw++
			}
			inWord = !space
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if onlyLines {
		_, err := fmt.Fprintln(p.Stdout, nl)
		return err
	}
	_, err := fmt.Fprintf(p.Stdout, "%d %d %d\n", nl, nw, nb)
	return err
}

// count parses -n N or -N (default 10).
func count(args []string) (int, error) {
	switch {
	case len(args) == 0:
		return 10, nil
	case len(args) == 2 && args[0] == "-n":
		return strconv.Atoi(args[1])
	case len(args) == 1 && strings.HasPrefix(args[0], "-"):
		return strconv.Atoi(args[0][1:])
	case len(args) == 1:
		return strconv.Atoi(args[0])
	}
	return 0, errors.New("usage: [-n N | -N]")
}

func head(ctx context.Context, p *proc.Proc) error {
	n, err := count(p.Args)
	if err != nil || n < 0 {
		return errors.New("usage: head [-n N | -N]")
	}
	if n == 0 {
		return nil
	}
	i := 0
	var werr error
	err = lines(ctx, p.Stdin, func(l string) bool {
		_, werr = fmt.Fprintln(p.Stdout, l)
		i++
		return i < n && werr == nil
	})
	if werr != nil {
		return werr
	}
	return err // returning closes stdin: the writer upstream stops
}

func tail(ctx context.Context, p *proc.Proc) error {
	n, err := count(p.Args)
	if err != nil || n < 0 {
		return errors.New("usage: tail [-n N | -N]")
	}
	ring := make([]string, 0, n)
	err = lines(ctx, p.Stdin, func(l string) bool {
		if n == 0 {
			return true
		}
		if len(ring) == n {
			ring = append(ring[1:], l)
		} else {
			ring = append(ring, l)
		}
		return true
	})
	if err != nil {
		return err
	}
	for _, l := range ring {
		if _, err := fmt.Fprintln(p.Stdout, l); err != nil {
			return err
		}
	}
	return nil
}

func sortProg(ctx context.Context, p *proc.Proc) error {
	reverse, numeric := false, false
	for _, a := range p.Args {
		switch a {
		case "-r":
			reverse = true
		case "-n":
			numeric = true
		case "-rn", "-nr":
			reverse, numeric = true, true
		default:
			return errors.New("usage: sort [-r] [-n]")
		}
	}
	var all []string
	if err := lines(ctx, p.Stdin, func(l string) bool { all = append(all, l); return true }); err != nil {
		return err
	}
	less := func(a, b string) bool { return a < b }
	if numeric {
		num := func(s string) float64 {
			f := strings.Fields(s)
			if len(f) == 0 {
				return 0
			}
			v, _ := strconv.ParseFloat(f[0], 64)
			return v
		}
		less = func(a, b string) bool { return num(a) < num(b) }
	}
	sort.SliceStable(all, func(i, j int) bool {
		if reverse {
			return less(all[j], all[i])
		}
		return less(all[i], all[j])
	})
	w := bufio.NewWriter(p.Stdout)
	for _, l := range all {
		w.WriteString(l)
		w.WriteByte('\n')
	}
	return w.Flush()
}

func yes(ctx context.Context, p *proc.Proc) error {
	s := "y"
	if len(p.Args) > 0 {
		s = strings.Join(p.Args, " ")
	}
	// A whole buffer of lines per write (like GNU yes): one 2-byte write
	// per line would make every line a hand-off to the reader, which on
	// several cores means a cross-core wake-up each time.
	line := s + "\n"
	buf := []byte(strings.Repeat(line, max(1, 8192/len(line))))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := p.Stdout.Write(buf); err != nil {
			return err // the reader went away: the normal end
		}
	}
}

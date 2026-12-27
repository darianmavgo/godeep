package coreutils

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/kernel/vfs"
)

func init() {
	prog.Register(prog.Program{Name: "cut", Usage: "cut [-d DELIM] [-s] (-f LIST | -c LIST) [FILE...]: select fields or characters", Main: cutProg})
	prog.Register(prog.Program{Name: "tr", Usage: "tr [-d] [-s] SET1 [SET2]: translate or delete characters from stdin", Main: trProg})
	prog.Register(prog.Program{Name: "diff", Usage: "diff [-u] [-q] FILE1 FILE2: compare files line by line", Main: diffProg})
	prog.Register(prog.Program{Name: "touch", Usage: "touch [-c] FILE...: create empty files if they do not exist", Main: touchProg})
	prog.Register(prog.Program{Name: "du", Usage: "du [-s] [-h] [-b] [PATH...]: estimate file space usage", Main: duProg})
}

func resolveVFSPath(ctx context.Context, dir, name string) (vfs.Volume, string, error) {
	ns, ok := vfs.FromContext(ctx)
	if !ok || ns == nil {
		return nil, "", fmt.Errorf("%s: no filesystems", name)
	}
	target := strings.ReplaceAll(name, "\\", "/")
	if !strings.HasPrefix(target, "/") && !strings.Contains(target, ":") {
		base := strings.ReplaceAll(dir, "\\", "/")
		if base == "" {
			base = "/"
		}
		target = path.Join(base, target)
	}
	return ns.Resolve(ctx, target)
}

// --- cut ---

type cutRange struct {
	start int // 1-based inclusive
	end   int // 1-based inclusive; 0 means unbounded (to end of line)
}

func parseCutList(spec string) ([]cutRange, error) {
	if spec == "" {
		return nil, errors.New("cut: empty list")
	}
	parts := strings.Split(spec, ",")
	out := make([]cutRange, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("cut: invalid list %q", spec)
		}
		if a, b, ok := strings.Cut(part, "-"); ok {
			start := 1
			if a != "" {
				n, err := strconv.Atoi(a)
				if err != nil || n < 1 {
					return nil, fmt.Errorf("cut: invalid range %q", part)
				}
				start = n
			}
			end := 0
			if b != "" {
				n, err := strconv.Atoi(b)
				if err != nil || n < 1 {
					return nil, fmt.Errorf("cut: invalid range %q", part)
				}
				if n < start {
					return nil, fmt.Errorf("cut: decreasing range %q", part)
				}
				end = n
			}
			out = append(out, cutRange{start: start, end: end})
		} else {
			n, err := strconv.Atoi(part)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("cut: invalid index %q", part)
			}
			out = append(out, cutRange{start: n, end: n})
		}
	}
	return out, nil
}

func inCutRanges(idx int, ranges []cutRange) bool {
	for _, r := range ranges {
		if idx >= r.start && (r.end == 0 || idx <= r.end) {
			return true
		}
	}
	return false
}

func cutProg(ctx context.Context, p *proc.Proc) error {
	delim := "\t"
	var fieldSpec, charSpec string
	suppress := false
	args := p.Args

	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 's':
				suppress = true
			case 'd', 'f', 'c':
				flag := arg[i]
				var val string
				if i+1 < len(arg) {
					val = arg[i+1:]
					i = len(arg)
				} else if len(args) > 0 {
					val = args[0]
					args = args[1:]
				} else {
					return fmt.Errorf("cut: option -%c requires an argument", flag)
				}
				switch flag {
				case 'd':
					if len([]rune(val)) != 1 {
						return errors.New("cut: delimiter must be a single character")
					}
					delim = val
				case 'f':
					fieldSpec = val
				case 'c':
					charSpec = val
				}
			default:
				return fmt.Errorf("cut: unknown flag -%c", arg[i])
			}
		}
	}

	if (fieldSpec == "" && charSpec == "") || (fieldSpec != "" && charSpec != "") {
		return errors.New("usage: cut [-d DELIM] [-s] (-f LIST | -c LIST) [FILE...]")
	}

	var ranges []cutRange
	var err error
	byChars := charSpec != ""
	if byChars {
		ranges, err = parseCutList(charSpec)
	} else {
		ranges, err = parseCutList(fieldSpec)
	}
	if err != nil {
		return err
	}

	w := bufio.NewWriter(p.Stdout)
	process := func(r io.Reader) error {
		var werr error
		err := lines(ctx, r, func(l string) bool {
			if byChars {
				runes := []rune(l)
				var sb strings.Builder
				for i, ch := range runes {
					if inCutRanges(i+1, ranges) {
						sb.WriteRune(ch)
					}
				}
				_, werr = fmt.Fprintln(w, sb.String())
				return werr == nil
			}
			if !strings.Contains(l, delim) {
				if suppress {
					return true
				}
				_, werr = fmt.Fprintln(w, l)
				return werr == nil
			}
			fields := strings.Split(l, delim)
			var selected []string
			for i, f := range fields {
				if inCutRanges(i+1, ranges) {
					selected = append(selected, f)
				}
			}
			_, werr = fmt.Fprintln(w, strings.Join(selected, delim))
			return werr == nil
		})
		if werr != nil {
			return werr
		}
		return err
	}

	if len(args) == 0 {
		if err := process(p.Stdin); err != nil {
			_ = w.Flush()
			return err
		}
		return w.Flush()
	}

	for _, name := range args {
		if err := ctx.Err(); err != nil {
			_ = w.Flush()
			return err
		}
		if name == "-" {
			if err := process(p.Stdin); err != nil {
				_ = w.Flush()
				return err
			}
			continue
		}
		fp, err := openVFSFile(ctx, p.Dir, name)
		if err != nil {
			_ = w.Flush()
			return err
		}
		perr := process(fp)
		_ = fp.Close()
		if perr != nil {
			_ = w.Flush()
			return perr
		}
	}
	return w.Flush()
}

// --- tr ---

func expandTrSet(spec string) ([]rune, error) {
	var out []rune
	runes := []rune(spec)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '[' && i+1 < len(runes) && runes[i+1] == ':' {
			rest := string(runes[i:])
			if end := strings.Index(rest, ":]"); end > 2 {
				cls := rest[2:end]
				switch cls {
				case "lower":
					for c := 'a'; c <= 'z'; c++ {
						out = append(out, c)
					}
				case "upper":
					for c := 'A'; c <= 'Z'; c++ {
						out = append(out, c)
					}
				case "digit":
					for c := '0'; c <= '9'; c++ {
						out = append(out, c)
					}
				case "alpha":
					for c := 'A'; c <= 'Z'; c++ {
						out = append(out, c)
					}
					for c := 'a'; c <= 'z'; c++ {
						out = append(out, c)
					}
				case "alnum":
					for c := '0'; c <= '9'; c++ {
						out = append(out, c)
					}
					for c := 'A'; c <= 'Z'; c++ {
						out = append(out, c)
					}
					for c := 'a'; c <= 'z'; c++ {
						out = append(out, c)
					}
				case "space":
					out = append(out, ' ', '\t', '\n', '\r', '\v', '\f')
				default:
					return nil, fmt.Errorf("tr: unknown character class [:%s:]", cls)
				}
				i += len([]rune(rest[:end+2])) - 1
				continue
			}
		}
		ch, consumed := decodeTrEscape(runes[i:])
		i += consumed - 1
		if i+2 < len(runes) && runes[i+1] == '-' {
			endCh, endConsumed := decodeTrEscape(runes[i+2:])
			if endCh < ch {
				return nil, fmt.Errorf("tr: invalid range %c-%c", ch, endCh)
			}
			for c := ch; c <= endCh; c++ {
				out = append(out, c)
			}
			i += 1 + endConsumed
			continue
		}
		out = append(out, ch)
	}
	return out, nil
}

func decodeTrEscape(runes []rune) (rune, int) {
	if runes[0] != '\\' || len(runes) < 2 {
		return runes[0], 1
	}
	switch runes[1] {
	case 'n':
		return '\n', 2
	case 't':
		return '\t', 2
	case 'r':
		return '\r', 2
	case 'v':
		return '\v', 2
	case 'f':
		return '\f', 2
	case '\\':
		return '\\', 2
	default:
		return runes[1], 2
	}
}

func trProg(ctx context.Context, p *proc.Proc) error {
	var del, squeeze bool
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 'd':
				del = true
			case 's':
				squeeze = true
			default:
				return fmt.Errorf("tr: unknown flag -%c", arg[i])
			}
		}
	}

	if len(args) == 0 || (del && !squeeze && len(args) != 1) || (!del && !squeeze && len(args) != 2) || len(args) > 2 {
		return errors.New("usage: tr [-d] [-s] SET1 [SET2]")
	}

	set1, err := expandTrSet(args[0])
	if err != nil {
		return err
	}
	var set2 []rune
	if len(args) == 2 {
		set2, err = expandTrSet(args[1])
		if err != nil {
			return err
		}
	}

	delSet := make(map[rune]bool)
	transMap := make(map[rune]rune)
	squeezeSet := make(map[rune]bool)

	if del {
		for _, r := range set1 {
			delSet[r] = true
		}
		if squeeze && len(set2) > 0 {
			for _, r := range set2 {
				squeezeSet[r] = true
			}
		}
	} else {
		if len(set2) > 0 {
			for i, r := range set1 {
				j := i
				if j >= len(set2) {
					j = len(set2) - 1
				}
				transMap[r] = set2[j]
			}
			if squeeze {
				for _, r := range set2 {
					squeezeSet[r] = true
				}
			}
		} else if squeeze {
			for _, r := range set1 {
				squeezeSet[r] = true
			}
		}
	}

	br := bufio.NewReader(p.Stdin)
	bw := bufio.NewWriter(p.Stdout)
	var prev rune
	hasPrev := false

	for {
		if err := ctx.Err(); err != nil {
			_ = bw.Flush()
			return err
		}
		r, _, err := br.ReadRune()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = bw.Flush()
			return err
		}
		if del && delSet[r] {
			continue
		}
		if !del && len(transMap) > 0 {
			if mapped, ok := transMap[r]; ok {
				r = mapped
			}
		}
		if squeeze && squeezeSet[r] && hasPrev && prev == r {
			continue
		}
		if _, err := bw.WriteRune(r); err != nil {
			return err
		}
		prev = r
		hasPrev = true
	}
	return bw.Flush()
}

// --- diff ---

type diffOp struct {
	kind byte // ' ', '-', '+'
	line string
}

func computeLineDiff(a, b []string) []diffOp {
	n, m := len(a), len(b)
	// LCS DP table.
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			ops = append(ops, diffOp{' ', a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, diffOp{'-', a[i]})
			i++
		} else {
			ops = append(ops, diffOp{'+', b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', a[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', b[j]})
	}
	return ops
}

func readAllLines(ctx context.Context, p *proc.Proc, name string) ([]string, error) {
	var r io.Reader
	if name == "-" {
		r = p.Stdin
	} else {
		fp, err := openVFSFile(ctx, p.Dir, name)
		if err != nil {
			return nil, err
		}
		defer fp.Close()
		r = fp
	}
	var out []string
	err := lines(ctx, r, func(l string) bool {
		out = append(out, l)
		return true
	})
	return out, err
}

func diffProg(ctx context.Context, p *proc.Proc) error {
	brief := false
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 'u':
				// unified format (default)
			case 'q':
				brief = true
			default:
				return fmt.Errorf("diff: unknown flag -%c", arg[i])
			}
		}
	}
	if len(args) != 2 {
		return errors.New("usage: diff [-u] [-q] FILE1 FILE2")
	}

	aLines, err := readAllLines(ctx, p, args[0])
	if err != nil {
		return err
	}
	bLines, err := readAllLines(ctx, p, args[1])
	if err != nil {
		return err
	}

	ops := computeLineDiff(aLines, bLines)
	changed := false
	for _, op := range ops {
		if op.kind != ' ' {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	if brief {
		fmt.Fprintf(p.Stdout, "Files %s and %s differ\n", args[0], args[1])
		return exitStatusErr(1)
	}

	w := bufio.NewWriter(p.Stdout)
	fmt.Fprintf(w, "--- %s\n", args[0])
	fmt.Fprintf(w, "+++ %s\n", args[1])

	const ctxLines = 3
	// Emit unified hunks around changed indices.
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		hunkStart := max(0, i-ctxLines)
		hunkEnd := i
		for hunkEnd < len(ops) {
			if ops[hunkEnd].kind != ' ' {
				hunkEnd++
				continue
			}
			// Check if another change is within 2*ctxLines.
			nextChange := -1
			for k := hunkEnd; k < len(ops) && k <= hunkEnd+2*ctxLines; k++ {
				if ops[k].kind != ' ' {
					nextChange = k
					break
				}
			}
			if nextChange >= 0 {
				hunkEnd = nextChange
			} else {
				hunkEnd = min(len(ops), hunkEnd+ctxLines)
				break
			}
		}

		// Compute 1-based line numbers for hunk header.
		aStart, bStart := 1, 1
		for k := 0; k < hunkStart; k++ {
			if ops[k].kind != '+' {
				aStart++
			}
			if ops[k].kind != '-' {
				bStart++
			}
		}
		aCount, bCount := 0, 0
		for k := hunkStart; k < hunkEnd; k++ {
			if ops[k].kind != '+' {
				aCount++
			}
			if ops[k].kind != '-' {
				bCount++
			}
		}
		fmt.Fprintf(w, "@@ -%d,%d +%d,%d @@\n", aStart, aCount, bStart, bCount)
		for k := hunkStart; k < hunkEnd; k++ {
			w.WriteByte(ops[k].kind)
			w.WriteString(ops[k].line)
			w.WriteByte('\n')
		}
		i = hunkEnd
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return exitStatusErr(1)
}

// --- touch ---

func touchProg(ctx context.Context, p *proc.Proc) error {
	noCreate := false
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 'c':
				noCreate = true
			default:
				return fmt.Errorf("touch: unknown flag -%c", arg[i])
			}
		}
	}
	if len(args) == 0 {
		return errors.New("usage: touch [-c] FILE...")
	}

	for _, name := range args {
		if err := ctx.Err(); err != nil {
			return err
		}
		vol, rel, err := resolveVFSPath(ctx, p.Dir, name)
		if err != nil {
			return err
		}
		if _, err := fs.Stat(vol, rel); err == nil {
			continue // already exists; preserve contents
		}
		if noCreate {
			continue
		}
		if !vfs.IsWritable(vol) {
			return fmt.Errorf("%s: %w", name, vfs.ErrReadOnly)
		}
		w := vol.(vfs.Writable)
		if err := w.WriteFile(rel, nil); err != nil {
			return err
		}
	}
	return nil
}

// --- du ---

func formatHumanSize(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(b)/float64(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(b)/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(b)/float64(1<<10))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

func formatDuSize(bytes int64, human, exactBytes bool) string {
	if human {
		return formatHumanSize(bytes)
	}
	if exactBytes {
		return strconv.FormatInt(bytes, 10)
	}
	if bytes == 0 {
		return "0"
	}
	return strconv.FormatInt((bytes+1023)/1024, 10)
}

func duProg(ctx context.Context, p *proc.Proc) error {
	var summary, human, exactBytes bool
	args := p.Args
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && len(args[0]) > 1 {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 's':
				summary = true
			case 'h':
				human = true
			case 'b':
				exactBytes = true
			default:
				return fmt.Errorf("du: unknown flag -%c", arg[i])
			}
		}
	}
	if len(args) == 0 {
		dir := p.Dir
		if dir == "" {
			dir = "/"
		}
		args = []string{dir}
	}

	w := bufio.NewWriter(p.Stdout)
	var walk func(vol vfs.Volume, rel, display string, isRoot bool) (int64, error)
	walk = func(vol vfs.Volume, rel, display string, isRoot bool) (int64, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		info, err := fs.Stat(vol, rel)
		if err != nil {
			return 0, err
		}
		if !info.IsDir() {
			sz := info.Size()
			if isRoot {
				fmt.Fprintf(w, "%s\t%s\n", formatDuSize(sz, human, exactBytes), display)
			}
			return sz, nil
		}
		entries, err := fs.ReadDir(vol, rel)
		if err != nil {
			return 0, err
		}
		var total int64
		for _, e := range entries {
			childRel := e.Name()
			if rel != "." && rel != "" {
				childRel = path.Join(rel, e.Name())
			}
			childDisplay := path.Join(display, e.Name())
			if strings.HasSuffix(display, ":") {
				childDisplay = display + e.Name()
			}
			sz, err := walk(vol, childRel, childDisplay, false)
			if err != nil {
				return 0, err
			}
			total += sz
		}
		if !summary || isRoot {
			fmt.Fprintf(w, "%s\t%s\n", formatDuSize(total, human, exactBytes), display)
		}
		return total, nil
	}

	for _, target := range args {
		vol, rel, err := resolveVFSPath(ctx, p.Dir, target)
		if err != nil {
			_ = w.Flush()
			return err
		}
		if _, err := walk(vol, rel, target, true); err != nil {
			_ = w.Flush()
			return err
		}
	}
	return w.Flush()
}

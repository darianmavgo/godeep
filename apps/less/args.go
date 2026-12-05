package less

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseArgs parses Linux less command-line flags and returns Options, file
// arguments, whether --help was requested, or an error.
func ParseArgs(args []string) (opts Options, files []string, showHelp bool, err error) {
	endOpts := false
	for _, a := range args {
		if endOpts {
			files = append(files, a)
			continue
		}
		if a == "--" {
			endOpts = true
			continue
		}
		if a == "-" {
			files = append(files, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			switch a {
			case "--help":
				return opts, nil, true, nil
			case "--LINE-NUMBERS":
				opts.LineNumbers = true
			case "--chop-long-lines":
				opts.ChopLongLines = true
			case "--ignore-case":
				opts.IgnoreCase = true
			case "--IGNORE-CASE":
				opts.IgnoreCaseAll = true
			case "--RAW-CONTROL-CHARS":
				opts.RawControl = true
			case "--quit-if-one-screen":
				opts.QuitIfOne = true
			case "--no-init":
				opts.NoInit = true
			case "--QUIT-AT-EOF":
				opts.QuitAtEOF = true
			default:
				return opts, nil, false, fmt.Errorf("unknown option %q", a)
			}
			continue
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			for _, ch := range a[1:] {
				switch ch {
				case 'h':
					return opts, nil, true, nil
				case 'N':
					opts.LineNumbers = true
				case 'S':
					opts.ChopLongLines = true
				case 'i':
					opts.IgnoreCase = true
				case 'I':
					opts.IgnoreCaseAll = true
				case 'R':
					opts.RawControl = true
				case 'F':
					opts.QuitIfOne = true
				case 'X':
					opts.NoInit = true
				case 'E':
					opts.QuitAtEOF = true
				default:
					return opts, nil, false, fmt.Errorf("unknown option -%c", ch)
				}
			}
			continue
		}
		if strings.HasPrefix(a, "+") && len(a) > 1 {
			cmd := a[1:]
			if cmd == "G" {
				opts.StartEnd = true
			} else if strings.HasPrefix(cmd, "/") {
				opts.StartSearch = cmd[1:]
			} else if n, nerr := strconv.Atoi(cmd); nerr == nil && n > 0 {
				opts.StartLine = n
			} else {
				return opts, nil, false, fmt.Errorf("invalid + command %q", a)
			}
			continue
		}
		files = append(files, a)
	}
	return opts, files, false, nil
}

// UsageText is printed by `less --help`.
const UsageText = `usage: less [-NSiIRFXE] [+N|+G|+/PATTERN] [FILE...]

  -N  --LINE-NUMBERS       show line numbers
  -S  --chop-long-lines    truncate long lines instead of wrapping
  -i  --ignore-case        smart-case search
  -I  --IGNORE-CASE        always case-insensitive search
  -R  --RAW-CONTROL-CHARS  pass through ANSI color sequences
  -F  --quit-if-one-screen quit if entire file fits on one screen
  -X  --no-init            do not clear screen on exit
  -E  --QUIT-AT-EOF        quit automatically at end of file
  +N  +G  +/PATTERN        start at line N, end of file, or first match

Keys: j/k/arrows line, Space/b page, d/u half-page, g/G top/bottom,
      /pattern ?pattern search, n/N next/prev, :n/:p next/prev file,
      -N/-S/-i toggle options, = status, h help, q quit.
`

package sh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"runtime"
	"strings"
	"time"

	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/ai"
)

const (
	aiMaxReadBytes   = 64 << 10
	aiMaxSearchFile  = 512 << 10
	aiMaxShellOutput = 64 << 10

	aiShellTimeout    = 60 * time.Second // run_shell's limit unless timeout_seconds says otherwise
	aiShellMaxTimeout = 30 * time.Minute
)

func aiToolDefs() []ai.ToolDef {
	return []ai.ToolDef{
		{
			Name:        "read_file",
			Description: "Read a text file from a godeep VFS path (e.g. /Volumes/GODEEPDATA/godeep/log.txt or /ram/notes.txt) with line numbers.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":       map[string]any{"type": "string", "description": "File path to read"},
					"start_line": map[string]any{"type": "integer", "description": "Optional 1-based start line"},
					"end_line":   map[string]any{"type": "integer", "description": "Optional 1-based end line"},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "write_file",
			Description: "Write or overwrite a file on a writable godeep volume (/ram, /Volumes/GODEEPDATA, /Volumes/host, etc.), creating parent directories if needed.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string", "description": "Destination file path"},
					"content": map[string]any{"type": "string", "description": "Full file contents"},
				},
				"required": []string{"path", "content"},
			},
		},
		{
			Name:        "edit_file",
			Description: "Replace exact text inside an existing file on a writable godeep volume.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":        map[string]any{"type": "string", "description": "File path to edit"},
					"old_text":    map[string]any{"type": "string", "description": "Exact substring to replace"},
					"new_text":    map[string]any{"type": "string", "description": "Replacement text"},
					"replace_all": map[string]any{"type": "boolean", "description": "Replace all occurrences (default false)"},
				},
				"required": []string{"path", "old_text", "new_text"},
			},
		},
		{
			Name:        "list_dir",
			Description: "List mounted VFS volumes at '/' or directory entries at a godeep path.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string", "description": "Directory or volume path (default: current directory or '/')"},
				},
			},
		},
		{
			Name:        "search_files",
			Description: "Search text files under a godeep path or across all mounted volumes for a substring or regular expression.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"pattern":     map[string]any{"type": "string", "description": "Substring or regex pattern to find"},
					"path":        map[string]any{"type": "string", "description": "Root path to search (default: current directory or '/')"},
					"max_results": map[string]any{"type": "integer", "description": "Maximum matches to return (default 50, max 200)"},
				},
				"required": []string{"pattern"},
			},
		},
		{
			Name:        "run_shell",
			Description: "Run a non-interactive godeep shell command (builtins like ps, lsdev, dmesg, lsblk, settings, curl, ping, ifconfig, df, etc.).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command":         map[string]any{"type": "string", "description": "Shell command line to run"},
					"timeout_seconds": map[string]any{"type": "integer", "description": "Optional time limit (default 60, max 1800); set it for builds, tests and downloads"},
				},
				"required": []string{"command"},
			},
		},
	}
}

func aiToolNeedsApproval(name string) bool {
	switch name {
	case "read_file", "list_dir", "search_files":
		return false
	default:
		return true
	}
}

func aiToolSummary(tc ai.ToolCall) string {
	var args map[string]any
	_ = json.Unmarshal(tc.Arguments, &args)
	switch tc.Name {
	case "read_file", "list_dir":
		if p, _ := args["path"].(string); p != "" {
			return p
		}
		return "/"
	case "write_file", "edit_file":
		if p, _ := args["path"].(string); p != "" {
			return p
		}
	case "search_files":
		pat, _ := args["pattern"].(string)
		p, _ := args["path"].(string)
		if p == "" {
			p = "/"
		}
		return fmt.Sprintf("%q in %s", pat, p)
	case "run_shell":
		if cmd, _ := args["command"].(string); cmd != "" {
			if len(cmd) > 80 {
				return cmd[:77] + "..."
			}
			return cmd
		}
	}
	return ""
}

func aiSystemPrompt(ctx context.Context, env Env, provider ai.Provider) string {
	cwd := env.Cwd
	if cwd == "" {
		cwd = "/"
	}
	var vols []string
	if env.FS != nil {
		vols = env.FS.Names(ctx)
	}
	volLine := "none"
	if len(vols) > 0 {
		volLine = strings.Join(vols, ", ")
	}
	return fmt.Sprintf(
		"You are %s running natively inside the GoDeep OS shell (%s/%s).\n"+
			"Current directory: %s\n"+
			"Mounted VFS volumes: %s\n"+
			"Paths use macOS-style root and volume syntax: /ram/tmp.txt, /Volumes/GODEEPDATA/godeep/log.txt, /Volumes/host/...\n"+
			"Use read_file, list_dir, search_files, write_file, edit_file, and run_shell when inspecting or changing the system. Keep replies concise and accurate to observed output.",
		ai.DisplayName(provider), runtime.GOOS, runtime.GOARCH, cwd, volLine,
	)
}

func aiExecTool(ctx context.Context, env Env, p *proc.Proc, tc ai.ToolCall) ai.ToolResult {
	res := ai.ToolResult{ToolCallID: tc.ID, Name: tc.Name}
	var out string
	var err error
	switch tc.Name {
	case "read_file":
		out, err = aiToolReadFile(ctx, env, tc.Arguments)
	case "write_file":
		out, err = aiToolWriteFile(ctx, env, tc.Arguments)
	case "edit_file":
		out, err = aiToolEditFile(ctx, env, tc.Arguments)
	case "list_dir":
		out, err = aiToolListDir(ctx, env, tc.Arguments)
	case "search_files":
		out, err = aiToolSearchFiles(ctx, env, tc.Arguments)
	case "run_shell":
		out, err = aiToolRunShell(ctx, env, p, tc.Arguments)
	default:
		err = fmt.Errorf("unknown tool %q", tc.Name)
	}
	if err != nil {
		res.IsError = true
		res.Content = err.Error()
		return res
	}
	res.Content = out
	return res
}

func aiToolReadFile(ctx context.Context, env Env, raw json.RawMessage) (string, error) {
	var args struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("read_file: bad arguments: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("read_file: path is required")
	}
	fsys, rel, err := openPath(ctx, env, args.Path)
	if err != nil {
		return "", err
	}
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "(empty file)", nil
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	start := 1
	if args.StartLine > 1 {
		start = args.StartLine
	}
	end := len(lines)
	if args.EndLine > 0 && args.EndLine < end {
		end = args.EndLine
	}
	if start > len(lines) {
		return fmt.Sprintf("(file has %d lines; start_line %d is past EOF)", len(lines), start), nil
	}
	var b strings.Builder
	truncated := false
	for i := start; i <= end; i++ {
		line := fmt.Sprintf("%d: %s\n", i, lines[i-1])
		if b.Len()+len(line) > aiMaxReadBytes {
			truncated = true
			break
		}
		b.WriteString(line)
	}
	if truncated {
		fmt.Fprintf(&b, "... (truncated at %d bytes; use start_line/end_line to read further)\n", aiMaxReadBytes)
	}
	return b.String(), nil
}

func aiToolWriteFile(ctx context.Context, env Env, raw json.RawMessage) (string, error) {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("write_file: bad arguments: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" {
		return "", errors.New("write_file: path is required")
	}
	w, rel, err := writable(ctx, env, args.Path)
	if err != nil {
		return "", err
	}
	if err := ensureParentDirs(w, rel); err != nil {
		return "", err
	}
	if err := w.WriteFile(rel, []byte(args.Content)); err != nil {
		return "", err
	}
	lines := 0
	if args.Content != "" {
		lines = strings.Count(args.Content, "\n") + 1
	}
	return fmt.Sprintf("wrote %d bytes (%d lines) to %s", len(args.Content), lines, args.Path), nil
}

func aiToolEditFile(ctx context.Context, env Env, raw json.RawMessage) (string, error) {
	var args struct {
		Path       string `json:"path"`
		OldText    string `json:"old_text"`
		NewText    string `json:"new_text"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("edit_file: bad arguments: %w", err)
	}
	if strings.TrimSpace(args.Path) == "" || args.OldText == "" {
		return "", errors.New("edit_file: path and old_text are required")
	}
	fsys, rel, err := openPath(ctx, env, args.Path)
	if err != nil {
		return "", err
	}
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return "", err
	}
	src := string(data)
	count := strings.Count(src, args.OldText)
	if count == 0 {
		return "", fmt.Errorf("edit_file: old_text not found in %s", args.Path)
	}
	if count > 1 && !args.ReplaceAll {
		return "", fmt.Errorf("edit_file: old_text matched %d times in %s; pass replace_all=true or include more context", count, args.Path)
	}
	var updated string
	replaced := 1
	if args.ReplaceAll {
		updated = strings.ReplaceAll(src, args.OldText, args.NewText)
		replaced = count
	} else {
		updated = strings.Replace(src, args.OldText, args.NewText, 1)
	}
	w, wrel, err := writable(ctx, env, args.Path)
	if err != nil {
		return "", err
	}
	if err := w.WriteFile(wrel, []byte(updated)); err != nil {
		return "", err
	}
	return fmt.Sprintf("replaced %d occurrence(s) in %s (%d bytes)", replaced, args.Path, len(updated)), nil
}

func ensureParentDirs(w vfs.Writable, rel string) error {
	dir := path.Dir(rel)
	if dir == "." || dir == "" || dir == "/" {
		return nil
	}
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	cur := ""
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		if fi, err := fs.Stat(w, cur); err == nil && fi.IsDir() {
			continue
		}
		if err := w.Mkdir(cur); err != nil {
			if fi, serr := fs.Stat(w, cur); serr == nil && fi.IsDir() {
				continue
			}
			return err
		}
	}
	return nil
}

func aiToolListDir(ctx context.Context, env Env, raw json.RawMessage) (string, error) {
	var args struct {
		Path string `json:"path"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &args)
	}
	target := strings.TrimSpace(args.Path)
	if target == "" {
		target = env.Cwd
	}
	if target == "" {
		target = "/"
	}
	if env.FS == nil {
		return "", errors.New("no filesystems")
	}
	volName, rel, isRoot, err := resolveShellPath(env, target)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if isRoot {
		for _, name := range env.FS.Names(ctx) {
			mode := "ro"
			if v, err := env.FS.Open(ctx, name); err == nil && vfs.IsWritable(v) {
				mode = "rw"
			}
			fmt.Fprintf(&b, "%s/\t(%s)\n", name, mode)
		}
		return b.String(), nil
	}
	vol, err := env.FS.Open(ctx, volName)
	if err != nil {
		return "", err
	}
	if rel == "" {
		rel = "."
	}
	ents, err := fs.ReadDir(vol, rel)
	if err != nil {
		return "", err
	}
	limit := min(len(ents), 200)
	for i := 0; i < limit; i++ {
		e := ents[i]
		if e.IsDir() {
			fmt.Fprintf(&b, "%s/\n", e.Name())
		} else if fi, err := e.Info(); err == nil {
			fmt.Fprintf(&b, "%s\t(%d B)\n", e.Name(), fi.Size())
		} else {
			fmt.Fprintf(&b, "%s\n", e.Name())
		}
	}
	if len(ents) > limit {
		fmt.Fprintf(&b, "... (%d more entries)\n", len(ents)-limit)
	}
	if b.Len() == 0 {
		return "(empty directory)", nil
	}
	return b.String(), nil
}

func aiToolSearchFiles(ctx context.Context, env Env, raw json.RawMessage) (string, error) {
	var args struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		MaxResults int    `json:"max_results"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("search_files: bad arguments: %w", err)
	}
	if args.Pattern == "" {
		return "", errors.New("search_files: pattern is required")
	}
	maxResults := args.MaxResults
	if maxResults <= 0 {
		maxResults = 50
	}
	if maxResults > 200 {
		maxResults = 200
	}
	target := strings.TrimSpace(args.Path)
	if target == "" {
		target = env.Cwd
	}
	if target == "" {
		target = "/"
	}
	if env.FS == nil {
		return "", errors.New("no filesystems")
	}

	var re *regexp.Regexp
	if compiled, err := regexp.Compile("(?i)" + args.Pattern); err == nil {
		re = compiled
	}
	lowerPat := strings.ToLower(args.Pattern)
	matchLine := func(line string) bool {
		if re != nil {
			return re.MatchString(line)
		}
		return strings.Contains(strings.ToLower(line), lowerPat)
	}

	volName, rel, isRoot, err := resolveShellPath(env, target)
	if err != nil {
		return "", err
	}
	var vols []string
	if isRoot {
		vols = env.FS.Names(ctx)
		rel = "."
	} else {
		vols = []string{volName}
		if rel == "" {
			rel = "."
		}
	}

	var b strings.Builder
	hits := 0
	for _, vn := range vols {
		if hits >= maxResults {
			break
		}
		vol, err := env.FS.Open(ctx, vn)
		if err != nil {
			continue
		}
		_ = fs.WalkDir(vol, rel, func(p string, d fs.DirEntry, werr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if werr != nil || d.IsDir() || hits >= maxResults {
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Size() > aiMaxSearchFile {
				return nil
			}
			data, err := fs.ReadFile(vol, p)
			if err != nil || len(data) > aiMaxSearchFile {
				return nil
			}
			sample := data
			if len(sample) > 512 {
				sample = sample[:512]
			}
			if bytes.IndexByte(sample, 0) >= 0 {
				return nil
			}
			lines := strings.Split(string(data), "\n")
			for idx, line := range lines {
				if matchLine(line) {
					trimmed := strings.TrimSpace(line)
					if len(trimmed) > 200 {
						trimmed = trimmed[:197] + "..."
					}
					fmt.Fprintf(&b, "%s:/%s:%d: %s\n", vn, strings.TrimPrefix(p, "./"), idx+1, trimmed)
					hits++
					if hits >= maxResults {
						return fs.SkipAll
					}
				}
			}
			return nil
		})
	}
	if hits == 0 {
		return "no matches", nil
	}
	return b.String(), nil
}

// aiShellLimit is how long run_shell lets a command run, from its timeout_seconds.
func aiShellLimit(secs int) time.Duration {
	if secs <= 0 {
		return aiShellTimeout
	}
	return time.Duration(min(secs, int(aiShellMaxTimeout/time.Second))) * time.Second
}

func aiToolRunShell(ctx context.Context, env Env, p *proc.Proc, raw json.RawMessage) (string, error) {
	var args struct {
		Command        string `json:"command"`
		TimeoutSeconds int    `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("run_shell: bad arguments: %w", err)
	}
	cmd := strings.TrimSpace(args.Command)
	if cmd == "" {
		return "", errors.New("run_shell: command is required")
	}
	limit := aiShellLimit(args.TimeoutSeconds)
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	buf := &cappedBuffer{max: aiMaxShellOutput}
	cmdEnv := env
	cmdEnv.Out = buf
	cmdEnv.In = strings.NewReader("")
	cmdEnv.TTY = nil
	shState := NewState()
	if env.Sh != nil {
		env.Sh.mu.Lock()
		maps.Copy(shState.vars, env.Sh.vars)
		if r := env.Sh.runner; r != nil && r.Dir != "" && cmdEnv.Cwd == "" {
			cmdEnv.Cwd = r.Dir
		}
		env.Sh.mu.Unlock()
	}
	cmdEnv.Sh = shState

	err := runMvdan(runCtx, cmdEnv, p, cmd)
	out := buf.String()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		return out + fmt.Sprintf("(stopped: the command hit its time limit of %s; pass a larger timeout_seconds, at most %d)", limit, int(aiShellMaxTimeout.Seconds())), nil
	}
	if err != nil {
		if out == "" {
			return "", err
		}
		return out + "\n(exit error: " + err.Error() + ")", nil
	}
	if out == "" {
		return "(ok, no output)", nil
	}
	return out, nil
}

type cappedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.max <= 0 || c.buf.Len() < c.max {
		avail := len(p)
		if c.max > 0 && c.buf.Len()+avail > c.max {
			avail = c.max - c.buf.Len()
			c.truncated = true
		}
		c.buf.Write(p[:avail])
	} else {
		c.truncated = true
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	s := c.buf.String()
	if c.truncated {
		return s + fmt.Sprintf("\n... (output truncated at %d bytes)", c.max)
	}
	return s
}

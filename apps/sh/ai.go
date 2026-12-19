package sh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"godeep/kernel/proc"
	"godeep/kernel/tty"
	"godeep/pkg/ai"
	"godeep/pkg/settings"
)

// claude, grok and antigravity are the three AI agents in godeep's shell,
// laid out the way Omarchy lays out its AI tools: each is a command of its
// own (claude, grok, gemini/antigravity), opens a chat in the terminal when
// run with no prompt, answers once with -p, and is one key away on the
// desktop (Super+A, Super+Shift+A, Super+Alt+A; the menu's AI section).
// Every one runs the same loop over pkg/ai: stream the reply, run the tools
// it asks for (aiToolDefs; writes and shell commands ask first), repeat.
// Conversations are kept in godeep.db (ai.sessions), credentials in the
// provider's namespace (ai_auth.go), defaults in ai.config.

func init() {
	for _, p := range ai.AllProviders() {
		builtins[string(p)] = builtin{aiUsage(p), aiAgentCmd(p)}
	}
	builtins["agy"] = builtin{aiUsageNamed("agy", ai.ProviderAntigravity), aiAgentCmd(ai.ProviderAntigravity)}
	builtins["gemini"] = builtin{"gemini ...: the same as agy / antigravity", aiAgentCmd(ai.ProviderAntigravity)}
	builtins["ai"] = builtin{
		"ai [status | sync | default PROVIDER | approve on|off | sessions [rm ID]]: the AI agents (claude, grok, agy/antigravity) and their credentials",
		aiCmd,
	}
}

func aiUsage(p ai.Provider) string {
	return aiUsageNamed(string(p), p)
}

func aiUsageNamed(cmd string, p ai.Provider) string {
	authHelp := "auth [import | key | model | base | clear]"
	if p == ai.ProviderAntigravity {
		authHelp = "auth [import | key | login | client | project | peer | fetch | refresh | model | base | clear]"
	}
	return fmt.Sprintf("%s [-m MODEL] [--peer HOST] [-p | -i] [-y | --mode auto] [-c | -r ID] [PROMPT]: chat with %s (no prompt: interactive; -p: answer once; -i: prompt then stay interactive; --peer HOST: use host CLI over GoOutside with no local key; -y: run tools without asking; -c: continue the last chat). %s %s | models | sessions",
		cmd, ai.DisplayName(p), cmd, authHelp)
}

// aiOpts are an agent command's flags.
type aiOpts struct {
	model       string
	peer        string
	mode        string
	print       bool
	interactive bool
	yes         bool
	noTools     bool
	resume      string // session ID, or "last"
	maxTurns    int
}

func aiAgentCmd(p ai.Provider) func(context.Context, Env, *proc.Proc, []string) error {
	return func(ctx context.Context, env Env, pr *proc.Proc, args []string) error {
		if len(args) > 0 && args[0] == "auth" {
			return aiAuthCmd(ctx, env, p, args[1:])
		}
		if len(args) > 0 && args[0] == "sessions" {
			return aiSessionsCmd(ctx, env, p, args[1:])
		}
		if len(args) > 0 && args[0] == "models" {
			return aiModelsCmd(ctx, env, p)
		}
		o := aiOpts{maxTurns: aiConfigInt(ctx, env, "max_turns", 25), yes: aiConfigBool(ctx, env, "auto_approve")}
		var words []string
		for i := 0; i < len(args); i++ {
			a := args[i]
			next := func() (string, error) {
				if i+1 >= len(args) {
					return "", fmt.Errorf("%s: %s needs a value", p, a)
				}
				i++
				return args[i], nil
			}
			var err error
			switch a {
			case "-p", "--print", "--prompt":
				o.print = true
			case "-i", "--prompt-interactive":
				o.interactive = true
			case "-y", "--yes", "--dangerously-skip-permissions":
				o.yes = true
			case "--mode":
				var mode string
				mode, err = next()
				if err == nil {
					m := strings.ToLower(strings.TrimSpace(mode))
					switch m {
					case "auto":
						o.yes = true
						o.mode = m
					case "accept-edits", "plan":
						o.mode = m
					default:
						err = fmt.Errorf("%s: unknown --mode %q (want auto, accept-edits, or plan)", p, mode)
					}
				}
			case "--peer", "-a":
				o.peer, err = next()
			case "--no-tools":
				o.noTools = true
			case "-c", "--continue":
				o.resume = "last"
			case "-m", "--model":
				o.model, err = next()
			case "-r", "--resume", "--conversation":
				o.resume, err = next()
			case "-h", "--help":
				fmt.Fprintln(env.out(), aiUsage(p))
				return nil
			default:
				words = append(words, a)
			}
			if err != nil {
				return err
			}
		}
		text := strings.TrimSpace(strings.Join(words, " "))
		if text == "" && env.TTY == nil && env.In != nil {
			b, err := io.ReadAll(io.LimitReader(env.In, 1<<20))
			if err != nil {
				return err
			}
			text = strings.TrimSpace(string(b))
		}
		sess, err := aiOpenSession(ctx, env, p, o)
		if err != nil {
			return err
		}
		if o.interactive {
			if text != "" {
				if err := aiTurn(ctx, env, pr, sess, &o, text); err != nil {
					return err
				}
			}
			if env.TTY == nil {
				return nil
			}
			return aiREPL(ctx, env, pr, sess, &o)
		}
		if text != "" || o.print {
			if text == "" {
				return fmt.Errorf("usage: %s -p PROMPT", p)
			}
			return aiTurn(ctx, env, pr, sess, &o, text)
		}
		if env.TTY == nil {
			return errors.New(aiUsage(p))
		}
		return aiREPL(ctx, env, pr, sess, &o)
	}
}

func aiModelsCmd(ctx context.Context, env Env, p ai.Provider) error {
	cur := aiResolveModel(ctx, env, p, "")
	if p != ai.ProviderAntigravity {
		fmt.Fprintf(env.out(), "%s: current model %s\n", p, cur)
		return nil
	}
	cred, _, err := aiLoadCredential(ctx, env, p)
	if err != nil {
		fmt.Fprintf(env.out(), "agy: current model %s (%v)\n", cur, err)
		return nil
	}
	cl, cleanup, err := aiHTTPClient(ctx, env)
	if err != nil {
		return err
	}
	defer cleanup()
	models, err := ai.ListGeminiModels(ctx, cl, aiResolveBaseURL(ctx, env, p), cred)
	if err != nil {
		return err
	}
	for _, m := range models {
		mark := "  "
		if m == cur {
			mark = "* "
		}
		fmt.Fprintln(env.out(), mark+m)
	}
	return nil
}

// aiOpenSession resumes a stored conversation or starts a new one.
func aiOpenSession(ctx context.Context, env Env, p ai.Provider, o aiOpts) (*ai.Session, error) {
	if o.resume != "" {
		id := o.resume
		if id == "last" {
			all, _ := aiListSessions(ctx, env)
			id = ""
			for _, s := range all { // newest first
				if s.Provider == p {
					id = s.ID
					break
				}
			}
			if id == "" {
				return nil, fmt.Errorf("%s: no earlier chat to continue", p)
			}
		}
		s, err := aiLoadSession(ctx, env, id)
		if err != nil {
			return nil, err
		}
		if o.model != "" {
			s.Model = o.model
		}
		s.Provider = p // a chat may move to another provider: the history is provider-neutral
		return s, nil
	}
	now := wallNow(env)()
	return &ai.Session{
		ID:        now.UTC().Format("20060102-150405") + "-" + string(p),
		Provider:  p,
		Model:     aiResolveModel(ctx, env, p, o.model),
		Cwd:       env.Cwd,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// SGR colors, Tokyo Night's terminal palette as Omarchy sets it.
const (
	aiDim   = "\x1b[90m"
	aiBlue  = "\x1b[34m"
	aiCyan  = "\x1b[36m"
	aiMag   = "\x1b[35m"
	aiYel   = "\x1b[33m"
	aiRed   = "\x1b[31m"
	aiBold  = "\x1b[1m"
	aiReset = "\x1b[0m"
)

func aiPaint(env Env, color, s string) string {
	if env.TTY == nil {
		return s
	}
	return color + s + aiReset
}

func aiREPL(ctx context.Context, env Env, pr *proc.Proc, sess *ai.Session, o *aiOpts) error {
	out := env.out()
	p := sess.Provider
	peer := ""
	if o.peer != "" {
		peer = o.peer
	}
	var src string
	var credErr error
	if peer != "" {
		src = "GoOutside peer " + peer
	} else {
		_, src, credErr = aiLoadCredential(ctx, env, p)
		if credErr != nil && p == ai.ProviderAntigravity {
			if fallbackPeer := antigravityResolvePeer(ctx, env, ""); fallbackPeer != "" {
				peer = fallbackPeer
				src = "GoOutside peer " + fallbackPeer
				credErr = nil
			}
		}
	}
	fmt.Fprintf(out, "%s %s\n", aiPaint(env, aiBold+aiMag, "✻ "+ai.DisplayName(p)), aiPaint(env, aiDim, "on godeep · "+sess.Model))
	if credErr != nil {
		// No chat without credentials or a peer: leave at once, back to the
		// shell, rather than open a prompt whose every turn would fail.
		fmt.Fprintln(out, aiPaint(env, aiRed, credErr.Error()))
		return statusErr(1)
	}
	fmt.Fprintln(out, aiPaint(env, aiDim, "auth: "+src))
	if n := len(sess.Messages); n > 0 {
		fmt.Fprintln(out, aiPaint(env, aiDim, fmt.Sprintf("continuing %s (%d messages): %s", sess.ID, n, sess.Title)))
	}
	fmt.Fprintln(out, aiPaint(env, aiDim, "/help for commands · ^D or /exit to leave"))
	for {
		fmt.Fprint(out, "\n"+aiPaint(env, aiCyan, "> "))
		line, err := env.TTY.ReadLine(ctx)
		if errors.Is(err, tty.ErrInterrupt) {
			continue
		}
		if err != nil { // io.EOF (^D) or the proc is going away
			fmt.Fprintln(out)
			return nil
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/") {
			done, err := aiSlash(ctx, env, sess, o, line)
			if err != nil {
				fmt.Fprintln(out, aiPaint(env, aiRed, err.Error()))
			}
			if done {
				return nil
			}
			continue
		}
		// ^C during a reply stops that reply, not the chat.
		tctx, cancel := context.WithCancel(ctx)
		stop := make(chan struct{})
		pr.Go(func(context.Context) {
			select {
			case <-env.TTY.Interrupts():
				cancel()
			case <-stop:
			}
		})
		err = aiTurn(tctx, env, pr, sess, o, line)
		close(stop)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if tctx.Err() != nil {
				err = errors.New("interrupted")
			}
			fmt.Fprintln(out, aiPaint(env, aiRed, err.Error()))
		}
	}
}

func aiSlash(ctx context.Context, env Env, sess *ai.Session, o *aiOpts, line string) (bool, error) {
	out := env.out()
	cmd, arg, _ := strings.Cut(line, " ")
	arg = strings.TrimSpace(arg)
	switch cmd {
	case "/exit", "/quit", "/q":
		return true, nil
	case "/help", "/?":
		for _, l := range []string{
			"/model [MODEL]   show or change the model for this chat",
			"/clear           start a new chat (the old one stays in ai sessions)",
			"/sessions        list stored chats",
			"/resume ID       switch to a stored chat",
			"/yes             run tools without asking (again: ask)",
			"/auth            show this provider's credentials",
			"/exit            leave (^D too)",
		} {
			fmt.Fprintln(out, l)
		}
	case "/model":
		if arg == "" {
			fmt.Fprintln(out, sess.Model)
			return false, nil
		}
		sess.Model = arg
		fmt.Fprintln(out, aiPaint(env, aiDim, "model: "+arg))
	case "/clear", "/new":
		fresh, err := aiOpenSession(ctx, env, sess.Provider, aiOpts{model: sess.Model})
		if err != nil {
			return false, err
		}
		*sess = *fresh
		fmt.Fprintln(out, aiPaint(env, aiDim, "new chat "+sess.ID))
	case "/sessions":
		return false, aiSessionsCmd(ctx, env, "", nil)
	case "/resume":
		if arg == "" {
			return false, errors.New("usage: /resume ID")
		}
		s, err := aiLoadSession(ctx, env, arg)
		if err != nil {
			return false, err
		}
		s.Provider = sess.Provider
		*sess = *s
		fmt.Fprintln(out, aiPaint(env, aiDim, fmt.Sprintf("continuing %s (%d messages)", s.ID, len(s.Messages))))
	case "/yes":
		o.yes = !o.yes
		fmt.Fprintln(out, aiPaint(env, aiDim, "run tools without asking: "+strconv.FormatBool(o.yes)))
	case "/auth":
		return false, aiAuthStatus(ctx, env, sess.Provider)
	default:
		return false, fmt.Errorf("unknown command %s (/help)", cmd)
	}
	return false, nil
}

// aiTurn sends text and runs the tool loop until the model answers without
// asking for a tool, then stores the conversation.
func aiTurn(ctx context.Context, env Env, pr *proc.Proc, sess *ai.Session, o *aiOpts, text string) error {
	out := env.out()
	p := sess.Provider
	if o.peer != "" {
		return aiPeerTurn(ctx, env, sess, o, o.peer, text)
	}
	cred, _, err := aiLoadCredential(ctx, env, p)
	if err != nil {
		if p == ai.ProviderAntigravity {
			if peer := antigravityResolvePeer(ctx, env, ""); peer != "" {
				return aiPeerTurn(ctx, env, sess, o, peer, text)
			}
		}
		return err
	}
	cl, cleanup, err := aiHTTPClient(ctx, env)
	if err != nil {
		return err
	}
	defer cleanup()
	client := &ai.Client{HTTP: cl}
	var tools []ai.ToolDef
	if !o.noTools {
		tools = aiToolDefs()
	}
	sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleUser, Text: text})
	sess.SetTitleFromFirstUser()
	defer func() { _ = aiSaveSession(ctx, env, sess) }()

	maxTurns := max(o.maxTurns, 1)
	for range maxTurns {
		req := ai.Request{
			Provider:  p,
			Model:     sess.Model,
			BaseURL:   aiResolveBaseURL(ctx, env, p),
			System:    aiSystemPrompt(ctx, env, p),
			Messages:  sess.Messages,
			Tools:     tools,
			MaxTokens: 8192,
		}
		wrote := false
		resp, err := client.Stream(ctx, req, cred, func(ev ai.Event) {
			if ev.Kind == ai.EventText && ev.Text != "" {
				io.WriteString(out, ev.Text)
				wrote = true
			}
		})
		if err != nil && !wrote {
			var apiErr *ai.APIError
			fallback := ""
			reason := ""
			if p == ai.ProviderClaude && cred.Kind == "oauth" && errors.As(err, &apiErr) && apiErr.StatusCode == 429 {
				fallback = ai.DefaultFallbackModel(p)
				reason = fmt.Sprintf("claude: %s rejected under OAuth (HTTP 429); switching to %s", req.Model, fallback)
			} else if p == ai.ProviderAntigravity && errors.As(err, &apiErr) && (apiErr.StatusCode == 429 || apiErr.StatusCode == 404 || apiErr.StatusCode == 503) {
				fallback = ai.DefaultFallbackModel(p)
				reason = fmt.Sprintf("agy: %s unavailable (HTTP %d); switching to %s", req.Model, apiErr.StatusCode, fallback)
			}
			if fallback != "" && req.Model != fallback {
				fmt.Fprintln(out, aiPaint(env, aiYel, reason))
				sess.Model = fallback
				req.Model = fallback
				resp, err = client.Stream(ctx, req, cred, func(ev ai.Event) {
					if ev.Kind == ai.EventText && ev.Text != "" {
						io.WriteString(out, ev.Text)
						wrote = true
					}
				})
			}
		}
		if wrote {
			fmt.Fprintln(out)
		}
		if err != nil {
			sess.Messages = sess.Messages[:len(sess.Messages)-1] // let the user try the same line again
			var apiErr *ai.APIError
			if p == ai.ProviderClaude && cred.Kind == "oauth" && errors.As(err, &apiErr) && apiErr.StatusCode == 429 {
				return fmt.Errorf("%w (OAuth rate limit or model restriction; try /model %s or store an API key with: secrets set ANTHROPIC_API_KEY)", err, ai.DefaultOAuthModel(p))
			}
			if p == ai.ProviderAntigravity && errors.As(err, &apiErr) {
				switch apiErr.StatusCode {
				case 401, 403:
					return fmt.Errorf("%w (store a Gemini API key with: secrets set GEMINI_API_KEY, or agy auth key KEY)", err)
				case 429:
					return fmt.Errorf("%w (rate limit; try -m gemini-2.5-flash or /model gemini-2.5-flash)", err)
				}
			}
			return err
		}
		sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleAssistant, Text: resp.Text, ToolCalls: resp.ToolCalls})
		sess.UpdatedAt = wallNow(env)()
		if len(resp.ToolCalls) == 0 {
			return nil
		}
		results := make([]ai.ToolResult, 0, len(resp.ToolCalls))
		for _, tc := range resp.ToolCalls {
			fmt.Fprintf(out, "%s %s\n", aiPaint(env, aiBlue, "● "+tc.Name), aiPaint(env, aiDim, aiToolSummary(tc)))
			if aiToolNeedsApproval(tc.Name) && !o.yes {
				ok, always, err := aiApprove(ctx, env, tc)
				if err != nil {
					return err
				}
				if always {
					o.yes = true
				}
				if !ok {
					results = append(results, ai.ToolResult{ToolCallID: tc.ID, Name: tc.Name, IsError: true,
						Content: "The user declined this tool call. Ask before trying something else."})
					fmt.Fprintln(out, aiPaint(env, aiYel, "  declined"))
					continue
				}
			}
			res := aiExecTool(ctx, env, pr, tc)
			results = append(results, res)
			fmt.Fprintln(out, aiPaint(env, aiDim, "  "+aiFirstLine(res)))
		}
		sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleTool, ToolResults: results})
	}
	return fmt.Errorf("%s: stopped after %d tool rounds (ai.config max_turns)", p, maxTurns)
}

// aiApprove asks before a tool that writes or runs something. Without a
// terminal there is no one to ask, so the call is declined.
func aiApprove(ctx context.Context, env Env, tc ai.ToolCall) (ok, always bool, err error) {
	if env.TTY == nil {
		return false, false, nil
	}
	if tc.Name == "write_file" || tc.Name == "edit_file" {
		var args map[string]any
		_ = json.Unmarshal(tc.Arguments, &args)
		if s, _ := args["new_text"].(string); s != "" {
			fmt.Fprintln(env.out(), aiPaint(env, aiDim, aiClipLines(s, 8)))
		} else if s, _ := args["content"].(string); s != "" {
			fmt.Fprintln(env.out(), aiPaint(env, aiDim, aiClipLines(s, 8)))
		}
	}
	fmt.Fprint(env.out(), aiPaint(env, aiYel, "  allow? [y]es / [n]o / [a]lways: "))
	line, err := env.TTY.ReadLine(ctx)
	if errors.Is(err, tty.ErrInterrupt) {
		return false, false, errors.New("interrupted")
	}
	if err != nil {
		return false, false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, false, nil
	case "a", "always":
		return true, true, nil
	}
	return false, false, nil
}

func aiFirstLine(r ai.ToolResult) string {
	s := strings.TrimSpace(r.Content)
	n := strings.Count(s, "\n") + 1
	first, _, _ := strings.Cut(s, "\n")
	if len(first) > 100 {
		first = first[:97] + "..."
	}
	if r.IsError {
		first = "error: " + first
	}
	if n > 1 {
		first += fmt.Sprintf(" (+%d lines)", n-1)
	}
	return first
}

func aiClipLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return "  " + strings.Join(lines, "\n  ")
	}
	return "  " + strings.Join(lines[:n], "\n  ") + fmt.Sprintf("\n  … (%d more lines)", len(lines)-n)
}

// --- sessions -------------------------------------------------------------

func aiSaveSession(ctx context.Context, env Env, s *ai.Session) error {
	if len(s.Messages) == 0 {
		return nil
	}
	st, err := aiStore(ctx, env)
	if err != nil {
		return err
	}
	return st.Put(ctx, settings.AISessions, s.ID, s)
}

func aiLoadSession(ctx context.Context, env Env, id string) (*ai.Session, error) {
	st, err := aiStore(ctx, env)
	if err != nil {
		return nil, err
	}
	var s ai.Session
	ok, err := st.Get(ctx, settings.AISessions, id, &s)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("ai: no session %q (ai sessions)", id)
	}
	return &s, nil
}

// aiListSessions returns the stored chats, newest first.
func aiListSessions(ctx context.Context, env Env) ([]ai.Session, error) {
	st, err := aiStore(ctx, env)
	if err != nil {
		return nil, err
	}
	items, err := st.List(ctx, settings.AISessions)
	if err != nil {
		return nil, err
	}
	out := make([]ai.Session, 0, len(items))
	for _, it := range items {
		var s ai.Session
		if json.Unmarshal(it.Value, &s) == nil {
			if s.ID == "" {
				s.ID = it.Key
			}
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b ai.Session) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out, nil
}

// aiStore is the database sessions and ai.config live in: the first one
// the credentials go to (this volume's godeep.db).
func aiStore(ctx context.Context, env Env) (*settings.Store, error) {
	stores, err := claudeStores(ctx, env)
	if err != nil {
		return nil, err
	}
	if len(stores) == 0 {
		return nil, errors.New("ai: no godeep.db")
	}
	return stores[0], nil
}

func aiSessionsCmd(ctx context.Context, env Env, p ai.Provider, args []string) error {
	if len(args) == 2 && args[0] == "rm" {
		st, err := aiStore(ctx, env)
		if err != nil {
			return err
		}
		return st.Delete(ctx, settings.AISessions, args[1])
	}
	if len(args) != 0 {
		return errors.New("usage: ai sessions [rm ID]")
	}
	all, err := aiListSessions(ctx, env)
	if err != nil {
		return err
	}
	shown := 0
	for _, s := range all {
		if p != "" && s.Provider != p {
			continue
		}
		fmt.Fprintf(env.out(), "%-30s %-11s %3d  %s\n", s.ID, s.Provider, len(s.Messages), s.Title)
		shown++
	}
	if shown == 0 {
		fmt.Fprintln(env.out(), "no chats yet")
	}
	return nil
}

// --- ai.config and the ai command ----------------------------------------

func aiConfigString(ctx context.Context, env Env, key string) string {
	st, err := aiStore(ctx, env)
	if err != nil {
		return ""
	}
	var v string
	if ok, err := st.Get(ctx, settings.AIConfig, key, &v); err == nil && ok {
		return v
	}
	return ""
}

func aiConfigBool(ctx context.Context, env Env, key string) bool {
	st, err := aiStore(ctx, env)
	if err != nil {
		return false
	}
	var v bool
	if ok, err := st.Get(ctx, settings.AIConfig, key, &v); err == nil && ok {
		return v
	}
	return false
}

func aiConfigInt(ctx context.Context, env Env, key string, def int) int {
	st, err := aiStore(ctx, env)
	if err != nil {
		return def
	}
	var v int
	if ok, err := st.Get(ctx, settings.AIConfig, key, &v); err == nil && ok && v > 0 {
		return v
	}
	return def
}

// aiDefaultProvider is ai.config default_provider, else claude.
func aiDefaultProvider(ctx context.Context, env Env) ai.Provider {
	if p, err := ai.ParseProvider(aiConfigString(ctx, env, "default_provider")); err == nil {
		return p
	}
	return ai.ProviderClaude
}

func aiCmd(ctx context.Context, env Env, pr *proc.Proc, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		def := aiDefaultProvider(ctx, env)
		for _, p := range ai.AllProviders() {
			mark := " "
			if p == def {
				mark = "*"
			}
			fmt.Fprint(env.out(), mark+" ")
			if err := aiAuthStatus(ctx, env, p); err != nil {
				fmt.Fprintln(env.out(), err)
			}
		}
		return nil
	case "sync", "install", "setup":
		return aiSyncCmd(ctx, env)
	case "default":
		if len(args) != 2 {
			fmt.Fprintln(env.out(), aiDefaultProvider(ctx, env))
			return nil
		}
		p, err := ai.ParseProvider(args[1])
		if err != nil {
			return err
		}
		st, err := aiStore(ctx, env)
		if err != nil {
			return err
		}
		return st.Put(ctx, settings.AIConfig, "default_provider", string(p))
	case "approve":
		if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
			return errors.New("usage: ai approve on|off (on: tools run without asking)")
		}
		st, err := aiStore(ctx, env)
		if err != nil {
			return err
		}
		return st.Put(ctx, settings.AIConfig, "auto_approve", args[1] == "on")
	case "sessions":
		return aiSessionsCmd(ctx, env, "", args[1:])
	case "chat":
		return aiAgentCmd(aiDefaultProvider(ctx, env))(ctx, env, pr, args[1:])
	default:
		// ai PROMPT: ask the default agent.
		return aiAgentCmd(aiDefaultProvider(ctx, env))(ctx, env, pr, args)
	}
}

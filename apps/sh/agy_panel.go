package sh

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"strings"
	"sync"

	"gioui.org/font"
	"gioui.org/layout"
	gioclip "gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/proc"
	"godeep/kernel/style"
	"godeep/pkg/ai"
	"godeep/pkg/panel"
)

const agyPanelTitle = "agy AI"

func init() {
	builtins["agy-ui"] = builtin{
		"agy-ui [PROVIDER]: open the desktop agy AI sidecar panel (claude, grok, antigravity)",
		agyUICmd,
	}
}

func agyUICmd(ctx context.Context, env Env, _ *proc.Proc, args []string) error {
	if env.OpenGio == nil {
		return errNeedsDesktop("agy-ui")
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: agy-ui [claude|grok|antigravity]")
	}
	if len(args) == 1 && args[0] != "" {
		p, err := ai.ParseProvider(args[0])
		if err != nil {
			return err
		}
		return env.OpenGio(ctx, agyPanelTitle, newAgyPanelAppFor(env, p))
	}
	return env.OpenGio(ctx, agyPanelTitle, newAgyPanelApp(env))
}

// agyAttachment is a quick context block (CWD or Clipboard) attached to the
// next prompt sent from the agy sidecar panel.
type agyAttachment struct {
	Kind  string
	Label string
	Body  string
}

type agyChatEntry struct {
	Role string // "user", "assistant", "error"
	Text string
}

type agyPanelApp struct {
	env   Env
	th    *material.Theme
	close func()

	ctx  context.Context
	stop context.CancelFunc
	wake chan struct{}

	mu          sync.Mutex
	provider    ai.Provider
	sess        *ai.Session
	entries     []agyChatEntry
	attachments []agyAttachment
	streaming   bool
	streamText  string
	cancelTurn  context.CancelFunc
	status      string
	statusErr   bool

	input       widget.Editor
	list        widget.List
	sendBtn     widget.Clickable
	cwdBtn      widget.Clickable
	clipBtn     widget.Clickable
	clearCtxBtn widget.Clickable
	newBtn      widget.Clickable
	provBtns    []widget.Clickable
	providers   []ai.Provider
	begun       bool
}

// newAgyPanelApp creates the Gio AI sidecar app using the default configured
// AI provider from godeep.db (or claude if unset).
func newAgyPanelApp(env Env) func(*material.Theme, func()) GioApp {
	p := aiDefaultProvider(context.Background(), env)
	return newAgyPanelAppFor(env, p)
}

func newAgyPanelAppFor(env Env, provider ai.Provider) func(*material.Theme, func()) GioApp {
	return func(th *material.Theme, close func()) GioApp {
		ctx, stop := context.WithCancel(context.Background())
		provs := ai.AllProviders()
		a := &agyPanelApp{
			env:       env,
			th:        th,
			close:     close,
			ctx:       ctx,
			stop:      stop,
			wake:      make(chan struct{}, 1),
			provider:  provider,
			providers: provs,
			provBtns:  make([]widget.Clickable, len(provs)),
		}
		a.input.SingleLine = true
		a.input.Submit = true
		a.list.Axis = layout.Vertical
		a.list.ScrollToEnd = true
		a.resetSessionLocked()
		return a
	}
}

func (a *agyPanelApp) Wake() <-chan struct{} { return a.wake }

func (a *agyPanelApp) poke() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *agyPanelApp) Closed() {
	a.mu.Lock()
	if a.cancelTurn != nil {
		a.cancelTurn()
		a.cancelTurn = nil
	}
	a.mu.Unlock()
	a.stop()
}

func (a *agyPanelApp) resetSessionLocked() {
	sess, err := aiOpenSession(a.ctx, a.env, a.provider, aiOpts{})
	if err != nil {
		sess = &ai.Session{
			Provider: a.provider,
			Model:    ai.DefaultModel(a.provider),
			Cwd:      a.env.Cwd,
		}
	}
	a.sess = sess
	a.entries = nil
	a.streamText = ""
	a.status = ""
	a.statusErr = false
}

// attachCWD captures the current working directory and a preview of its
// entries as a context attachment for the next prompt.
func (a *agyPanelApp) attachCWD() {
	cwd := a.env.Cwd
	if cwd == "" {
		cwd = "/"
	}
	var body strings.Builder
	body.WriteString("Current working directory: ")
	body.WriteString(cwd)
	count := 0
	if a.env.FS != nil {
		if fsys, rel, err := openPath(a.ctx, a.env, cwd); err == nil {
			if ents, err := fs.ReadDir(fsys, rel); err == nil {
				count = len(ents)
				if count > 0 {
					body.WriteString("\nEntries:")
					for i, e := range ents {
						if i >= 20 {
							fmt.Fprintf(&body, "\n... (+%d more)", count-20)
							break
						}
						name := e.Name()
						if e.IsDir() {
							name += "/"
						}
						body.WriteString("\n- ")
						body.WriteString(name)
					}
				}
			}
		}
	}
	label := fmt.Sprintf("CWD: %s", cwd)
	if count > 0 {
		label = fmt.Sprintf("CWD: %s (%d)", cwd, count)
	}
	a.setAttachment(agyAttachment{Kind: "CWD", Label: label, Body: body.String()})
}

// attachClipboard captures the current desktop clipboard contents as a context
// attachment for the next prompt.
func (a *agyPanelApp) attachClipboard() {
	data, err := pasteClipboard(a.ctx, a.env, "")
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		a.mu.Lock()
		a.status = "clipboard is empty"
		a.statusErr = false
		a.mu.Unlock()
		return
	}
	text := string(data)
	const maxClip = 8 << 10
	if len(text) > maxClip {
		text = text[:maxClip] + "\n… (truncated)"
	}
	a.setAttachment(agyAttachment{
		Kind:  "Clipboard",
		Label: fmt.Sprintf("Clipboard (%d chars)", len(data)),
		Body:  "Clipboard contents:\n" + text,
	})
}

func (a *agyPanelApp) setAttachment(att agyAttachment) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.attachments {
		if a.attachments[i].Kind == att.Kind {
			a.attachments[i] = att
			a.status = "attached " + att.Label
			a.statusErr = false
			return
		}
	}
	a.attachments = append(a.attachments, att)
	a.status = "attached " + att.Label
	a.statusErr = false
}

func (a *agyPanelApp) submitPrompt(raw string) {
	prompt := strings.TrimSpace(raw)
	if prompt == "" {
		return
	}
	a.mu.Lock()
	if a.streaming {
		a.mu.Unlock()
		return
	}
	var full strings.Builder
	if len(a.attachments) > 0 {
		full.WriteString("<context>\n")
		for _, att := range a.attachments {
			full.WriteString(att.Body)
			full.WriteString("\n\n")
		}
		full.WriteString("</context>\n\n")
	}
	full.WriteString(prompt)
	fullPrompt := full.String()
	displayPrompt := prompt
	if len(a.attachments) > 0 {
		var labels []string
		for _, att := range a.attachments {
			labels = append(labels, att.Label)
		}
		displayPrompt = "[" + strings.Join(labels, " · ") + "]\n" + prompt
	}
	a.attachments = nil
	a.entries = append(a.entries, agyChatEntry{Role: "user", Text: displayPrompt})
	a.streaming = true
	a.streamText = ""
	a.status = "thinking…"
	a.statusErr = false
	reqCtx, cancel := context.WithCancel(a.ctx)
	a.cancelTurn = cancel
	sess := a.sess
	prov := a.provider
	a.mu.Unlock()

	run := func() {
		defer func() {
			cancel()
			a.mu.Lock()
			a.streaming = false
			a.cancelTurn = nil
			a.mu.Unlock()
			a.poke()
		}()
		a.runStreamTurn(reqCtx, prov, sess, fullPrompt)
	}
	if a.env.Table != nil {
		proc.Kthread("agy-panel", run)
	} else {
		go run()
	}
}

func (a *agyPanelApp) runStreamTurn(ctx context.Context, p ai.Provider, sess *ai.Session, prompt string) {
	cred, _, err := aiLoadCredential(ctx, a.env, p)
	if err != nil {
		a.finishError(fmt.Errorf("%w (run 'ai status' or '%s auth' in a terminal)", err, p))
		return
	}
	cl, cleanup, err := aiHTTPClient(ctx, a.env)
	if err != nil {
		a.finishError(err)
		return
	}
	defer cleanup()

	sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleUser, Text: prompt})
	sess.SetTitleFromFirstUser()

	client := &ai.Client{HTTP: cl}
	req := ai.Request{
		Provider:  p,
		Model:     sess.Model,
		BaseURL:   aiResolveBaseURL(ctx, a.env, p),
		System:    aiSystemPrompt(ctx, a.env, p),
		Messages:  sess.Messages,
		MaxTokens: 4096,
	}
	resp, err := client.Stream(ctx, req, cred, func(ev ai.Event) {
		if ev.Kind == ai.EventText && ev.Text != "" {
			a.mu.Lock()
			a.streamText += ev.Text
			a.status = "streaming…"
			a.mu.Unlock()
			a.poke()
		}
	})
	if err != nil {
		if len(sess.Messages) > 0 {
			sess.Messages = sess.Messages[:len(sess.Messages)-1]
		}
		a.finishError(err)
		return
	}

	reply := resp.Text
	if reply == "" {
		a.mu.Lock()
		reply = a.streamText
		a.mu.Unlock()
	}
	sess.Messages = append(sess.Messages, ai.Message{Role: ai.RoleAssistant, Text: reply})
	sess.UpdatedAt = wallNow(a.env)()
	_ = aiSaveSession(ctx, a.env, sess)

	a.mu.Lock()
	a.entries = append(a.entries, agyChatEntry{Role: "assistant", Text: reply})
	a.streamText = ""
	a.status = ""
	a.statusErr = false
	a.mu.Unlock()
	a.poke()
}

func (a *agyPanelApp) finishError(err error) {
	a.mu.Lock()
	a.streamText = ""
	a.entries = append(a.entries, agyChatEntry{Role: "error", Text: err.Error()})
	a.status = err.Error()
	a.statusErr = true
	a.mu.Unlock()
	a.poke()
}

func (a *agyPanelApp) Frame(gtx layout.Context) {
	if !a.begun {
		a.begun = true
	}

	// Process editor submit (Enter).
	for {
		ev, ok := a.input.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			txt := a.input.Text()
			a.input.SetText("")
			a.submitPrompt(txt)
		}
	}

	// Process button clicks.
	if a.cwdBtn.Clicked(gtx) {
		a.attachCWD()
	}
	if a.clipBtn.Clicked(gtx) {
		a.attachClipboard()
	}
	if a.clearCtxBtn.Clicked(gtx) {
		a.mu.Lock()
		a.attachments = nil
		a.status = ""
		a.mu.Unlock()
	}
	if a.newBtn.Clicked(gtx) {
		a.mu.Lock()
		if a.cancelTurn != nil {
			a.cancelTurn()
		}
		a.resetSessionLocked()
		a.mu.Unlock()
	}
	for i := range a.provBtns {
		if a.provBtns[i].Clicked(gtx) {
			a.mu.Lock()
			if !a.streaming && a.provider != a.providers[i] {
				a.provider = a.providers[i]
				a.resetSessionLocked()
			}
			a.mu.Unlock()
		}
	}
	if a.sendBtn.Clicked(gtx) {
		a.mu.Lock()
		busy := a.streaming
		cancel := a.cancelTurn
		a.mu.Unlock()
		if busy && cancel != nil {
			cancel()
		} else {
			txt := a.input.Text()
			a.input.SetText("")
			a.submitPrompt(txt)
		}
	}

	// Snapshot thread-safe state for layout.
	a.mu.Lock()
	prov := a.provider
	model := ""
	if a.sess != nil {
		model = a.sess.Model
	}
	entries := append([]agyChatEntry(nil), a.entries...)
	atts := append([]agyAttachment(nil), a.attachments...)
	streaming := a.streaming
	streamText := a.streamText
	status := a.status
	statusErr := a.statusErr
	a.mu.Unlock()

	if streaming && streamText != "" {
		entries = append(entries, agyChatEntry{Role: "assistant", Text: streamText + "▌"})
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.header(gtx, look, prov, model)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return agyRule(gtx, look.Edge)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.transcript(gtx, look, prov, entries)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return agyRule(gtx, look.Edge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.composer(gtx, look, atts, streaming, status, statusErr)
		}),
	)
}

func (a *agyPanelApp) header(gtx layout.Context, look style.Look, prov ai.Provider, model string) layout.Dimensions {
	paint.FillShape(gtx.Ops, look.Side, gioclip.Rect{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(46))}.Op())
	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(a.th, 14, "✻ agy · "+ai.DisplayName(prov))
				l.Font.Weight = font.Bold
				l.Color = look.Text
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if model == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, panel.Line(a.th, 11, model, look.Muted))
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
			}),
		}
		for i, p := range a.providers {
			i, p := i, p
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if p == prov {
						return panel.Primary(a.th, &a.provBtns[i], string(p))(gtx)
					}
					return panel.Button(a.th, &a.provBtns[i], string(p))(gtx)
				})
			}))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 4}.Layout(gtx, panel.Button(a.th, &a.newBtn, "New"))
		}))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	})
}

func (a *agyPanelApp) transcript(gtx layout.Context, look style.Look, prov ai.Provider, entries []agyChatEntry) layout.Dimensions {
	if len(entries) == 0 {
		return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return panel.Card(gtx, a.th, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(panel.Title(a.th, "OS-Native AI Sidecar")),
					layout.Rigid(panel.Note(a.th, fmt.Sprintf("Connected to %s. Use Attach CWD or Attach Clipboard below to include workspace context, then ask a question.", ai.DisplayName(prov)))),
				)
			})
		})
	}
	return layout.Inset{Top: 8, Bottom: 8, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(a.th, &a.list).Layout(gtx, len(entries), func(gtx layout.Context, i int) layout.Dimensions {
			e := entries[i]
			edge := look.Edge
			roleLabel := ai.DisplayName(prov)
			roleColor := look.Accent
			switch e.Role {
			case "user":
				edge = look.Control
				roleLabel = "You"
				roleColor = look.Muted
			case "error":
				edge = style.Bad
				roleLabel = "Error"
				roleColor = style.Bad
			}
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return panel.CardEdge(gtx, a.th, edge, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(a.th, 11, strings.ToUpper(roleLabel))
							l.Font.Weight = font.Bold
							l.Color = roleColor
							return layout.Inset{Bottom: 4}.Layout(gtx, l.Layout)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(a.th, 13, e.Text)
							l.Color = look.Text
							return l.Layout(gtx)
						}),
					)
				})
			})
		})
	})
}

func (a *agyPanelApp) composer(gtx layout.Context, look style.Look, atts []agyAttachment, streaming bool, status string, statusErr bool) layout.Dimensions {
	return layout.Inset{Top: 8, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				row := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 6}.Layout(gtx, panel.Button(a.th, &a.cwdBtn, "Attach CWD"))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 6}.Layout(gtx, panel.Button(a.th, &a.clipBtn, "Attach Clipboard"))
					}),
				}
				if len(atts) > 0 {
					var labels []string
					for _, att := range atts {
						labels = append(labels, att.Label)
					}
					row = append(row,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: 4, Right: 6}.Layout(gtx, panel.Line(a.th, 11, strings.Join(labels, " · "), look.Accent))
						}),
						layout.Rigid(panel.Button(a.th, &a.clearCtxBtn, "Clear")),
					)
				} else if status != "" {
					c := look.Muted
					if statusErr {
						c = style.Bad
					}
					row = append(row, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 4}.Layout(gtx, panel.Line(a.th, 11, status, c))
					}))
				}
				return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return panel.Field(gtx, a.th, &a.input, "Ask agy… (Enter to send)")
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if streaming {
							return panel.Danger(a.th, &a.sendBtn, "Stop")(gtx)
						}
						return panel.Primary(a.th, &a.sendBtn, "Send")(gtx)
					}),
				)
			}),
		)
	})
}

func agyRule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, gioclip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

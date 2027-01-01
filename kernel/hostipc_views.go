package kernel

import (
	"context"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/darianmavgo/hostui/hostipc"
	"github.com/darianmavgo/hostui/uidsl"
	"github.com/darianmavgo/hostui/uitree"
	"github.com/darianmavgo/hostui/uiview"
	qml "github.com/darianmavgo/hostui/qml/template"
	swiftui "github.com/darianmavgo/hostui/swiftui/template"
	xaml "github.com/darianmavgo/hostui/xaml/template"
)

// The views godeep sends to native UIs (ui.view, ui.input; pkg/uiview).
// Their templates are part of godeep (views/), one per markup: the UI
// loads what it is given and knows nothing of what the view means.
//
//go:embed views
var viewFiles embed.FS

// focusTemplates are parsed once; executing them is safe from many
// goroutines.
var focusTemplates = sync.OnceValue(func() map[string]uiview.Executer { return viewTemplates("focus") })

func viewTemplates(name string) map[string]uiview.Executer {
	return map[string]uiview.Executer{
		"xaml":    xaml.Must(xaml.ParseFS(viewFiles, "views/"+name+".xaml")),
		"qml":     qml.Must(qml.ParseFS(viewFiles, "views/"+name+".qml")),
		"swiftui": swiftui.Must(swiftui.ParseFS(viewFiles, "views/"+name+".swiftui")),
	}
}

// views is built per call: a view's data and inputs go through this
// service's own settings and focus calls (local or remote).
func (s *hostIPCService) views() *uiview.Registry {
	r := &uiview.Registry{}
	r.Add(s.appView())
	r.Add(s.focusView())
	r.Add(s.filesView())
	r.Add(s.devicesView())
	r.Add(s.winshellView())
	r.Add(s.launcherView())
	r.Add(s.barView())
	r.Add(s.cliphistView())
	r.Add(s.quickView())
	r.Add(s.showcaseView())
	r.Add(s.liveView())
	return r
}

// viewNotes is the last line each view's input produced, shown in the view.
type viewNotes struct {
	mu    sync.Mutex
	notes map[string]string
	kicks map[chan struct{}]bool
}

func (n *viewNotes) set(view, note string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.notes == nil {
		n.notes = map[string]string{}
	}
	n.notes[view] = note
	for k := range n.kicks {
		select {
		case k <- struct{}{}:
		default:
		}
	}
}

func (n *viewNotes) get(view string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.notes[view]
}

func (n *viewNotes) watch() (chan struct{}, func()) {
	k := make(chan struct{}, 1)
	n.mu.Lock()
	if n.kicks == nil {
		n.kicks = map[chan struct{}]bool{}
	}
	n.kicks[k] = true
	n.mu.Unlock()
	return k, func() { n.mu.Lock(); delete(n.kicks, k); n.mu.Unlock() }
}

// sharedNotes: every connection's views show the same notes (one godeep).
var sharedNotes viewNotes

type focusSite struct{ Name, ID string }

type focusViewData struct {
	Title, Remaining, Note    string
	Active                    bool
	Blocked, Allowed, Presets []focusSite
}

func sites(names []string, skip map[string]bool) []focusSite {
	var out []focusSite
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" && !skip[n] {
			out = append(out, focusSite{Name: n, ID: hex.EncodeToString([]byte(n))})
		}
	}
	return out
}

func (s *hostIPCService) focusView() *uiview.View {
	return &uiview.View{
		Name:      "focus",
		Templates: focusTemplates(),
		Data: func(ctx context.Context) (any, error) {
			st, err := s.focusStatus(ctx)
			if err != nil {
				return nil, err
			}
			d := focusViewData{Active: st.Active, Note: sharedNotes.get("focus")}
			if st.Active {
				d.Title = "Focus: blocking until " + st.EndsAt
				d.Remaining = (time.Duration(st.RemainingSec) * time.Second).String() + " left"
			} else {
				d.Title = "Focus: off"
				d.Remaining = "Pick sites, then a length of time. A block covers the whole computer."
			}
			d.Blocked = sites(st.BlockedHosts, nil)
			d.Allowed = sites(st.AllowedHosts, nil)
			// Quick-block sites: ui_targets' focus_presets, less those
			// already blocked.
			if tr, err := s.uiTarget(ctx, ""); err == nil {
				have := map[string]bool{}
				for _, b := range st.BlockedHosts {
					have[b] = true
				}
				d.Presets = sites(strings.Split(tr.Fields["focus_presets"], ","), have)
			}
			return d, nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			var fp hostipc.FocusActionParams
			switch {
			case id == "site" && event == "submit":
				fp = hostipc.FocusActionParams{Action: "block", Hosts: []string{value}}
			case (id == "block" || id == "allow") && event == "click":
				fp = hostipc.FocusActionParams{Action: id, Hosts: []string{formField(value, "site")}}
			case strings.HasPrefix(id, "start_") && event == "click":
				fp = hostipc.FocusActionParams{Action: "start", Spec: strings.TrimPrefix(id, "start_")}
			case id == "stop" && event == "click":
				fp = hostipc.FocusActionParams{Action: "stop"}
			case event == "click" && (strings.HasPrefix(id, "unblock_") || strings.HasPrefix(id, "unallow_") || strings.HasPrefix(id, "preset_")):
				action, h, _ := strings.Cut(id, "_")
				name, err := hex.DecodeString(h)
				if err != nil {
					return "", fmt.Errorf("focus view: bad id %s", id)
				}
				if action == "preset" {
					action = "block"
				}
				fp = hostipc.FocusActionParams{Action: action, Hosts: []string{string(name)}}
			default:
				return "", nil // not an input this view acts on
			}
			res, err := s.focusAction(ctx, &fp)
			if err != nil {
				return strings.TrimPrefix(err.Error(), "focus: "), nil
			}
			var parts []string
			if len(res.Changed) > 0 {
				parts = append(parts, strings.Join(res.Changed, ", "))
			}
			if len(res.Rejected) > 0 {
				parts = append(parts, "not added: "+strings.Join(res.Rejected, "; "))
			}
			if res.SyncNote != "" {
				parts = append(parts, res.SyncNote)
			}
			return strings.Join(parts, " · "), nil
		},
	}
}

// formField reads one text field from a click's value: the view's text
// fields as a JSON object.
func formField(value, id string) string {
	var m map[string]string
	if json.Unmarshal([]byte(value), &m) == nil {
		return m[id]
	}
	return ""
}

func (s *hostIPCService) handleUIView(ctx context.Context, params []byte, st *hostipc.Stream) (any, error) {
	var p hostipc.UIViewParams
	if err := proto.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	v, err := s.views().Get(p.View)
	if err != nil {
		return nil, err
	}
	if _, ok := v.Templates[p.Format]; !ok {
		return nil, fmt.Errorf("ui.view: %s has no %q markup (xaml, qml, swiftui)", p.View, p.Format)
	}
	if err := st.SendResponse(true, &hostipc.Subscribed{Subscribed: true}, ""); err != nil {
		return hostipc.ErrAlreadyResponded, nil
	}
	kick, stop := sharedNotes.watch()
	defer stop()
	if p.View == "live" {
		liveKick, stopLive := uidsl.Watch()
		defer stopLive()
		kick = liveKick
	}
	every := time.Duration(p.IntervalMs) * time.Millisecond
	if every < 250*time.Millisecond {
		every = time.Second
	}
	_ = v.Watch(ctx, p.Format, every, kick, func(f uiview.Frame) error {
		return st.WriteMessage(frameProto(f))
	})
	return hostipc.ErrAlreadyResponded, nil
}

func frameProto(f uiview.Frame) *hostipc.UIViewFrame {
	out := &hostipc.UIViewFrame{Version: f.Version, Full: f.Full, Markup: f.Markup, Error: f.Error}
	for _, p := range f.Patches {
		out.Patches = append(out.Patches, patchProto(p))
	}
	return out
}

func patchProto(p uitree.Patch) *hostipc.UIPatch {
	return &hostipc.UIPatch{Op: p.Op, Id: p.ID, Prop: p.Prop, Value: p.Value, Markup: p.Markup}
}

func (s *hostIPCService) handleUIInput(ctx context.Context, params []byte) (*hostipc.UIInputResult, error) {
	var p hostipc.UIInputParams
	if err := proto.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	v, err := s.views().Get(p.View)
	if err != nil {
		return nil, err
	}
	if v.Input == nil {
		return nil, errors.New("ui.input: " + p.View + " takes no input")
	}
	note, err := v.Input(ctx, p.Id, p.Event, p.Value)
	if err != nil {
		return nil, err
	}
	sharedNotes.set(p.View, note) // every open copy of the view shows it
	return &hostipc.UIInputResult{Note: note}, nil
}

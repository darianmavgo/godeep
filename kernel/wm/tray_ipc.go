package wm

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"godeep/kernel/ipc"
)

// TrayIconPort is the ipc.Namespace port published by a running desktop so any
// GoDeep program can register, update, list, or remove custom status pills in
// the top bar.
const TrayIconPort = "tray.icon"

// CustomPillPrefix prefixes third-party tray pill IDs in BarStatus so they
// never collide with built-in system pills (cpu, wifi, clock, ...).
const CustomPillPrefix = "icon:"

// CustomPillID returns the BarStatus pill ID for a custom tray icon name.
func CustomPillID(name string) string { return CustomPillPrefix + name }

// TrayIcon is one third-party status pill registered over TrayIconPort.
type TrayIcon struct {
	Name    string
	Label   string
	Tooltip string
	Alert   bool
}

// TrayIconRequest is sent to TrayIconPort.
// Op is one of "set", "del", or "list".
type TrayIconRequest struct {
	Op      string
	Name    string
	Label   string
	Tooltip string
	Alert   bool
}

// TrayIconResponse is returned by TrayIconPort.
type TrayIconResponse struct {
	Icons []TrayIcon
	Err   string
}

// TrayRegistry holds third-party tray pills in insertion order. Safe for
// concurrent use.
type TrayRegistry struct {
	mu    sync.Mutex
	order []string
	icons map[string]TrayIcon
}

// NewTrayRegistry returns an empty TrayRegistry.
func NewTrayRegistry() *TrayRegistry {
	return &TrayRegistry{icons: make(map[string]TrayIcon)}
}

// Set adds or updates a custom tray pill. Name and Label must be non-empty.
func (r *TrayRegistry) Set(icon TrayIcon) error {
	icon.Name = strings.TrimSpace(icon.Name)
	icon.Label = strings.TrimSpace(icon.Label)
	if icon.Name == "" {
		return errors.New("tray: name is required")
	}
	if icon.Label == "" {
		return errors.New("tray: label is required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.icons == nil {
		r.icons = make(map[string]TrayIcon)
	}
	if _, exists := r.icons[icon.Name]; !exists {
		r.order = append(r.order, icon.Name)
	}
	r.icons[icon.Name] = icon
	return nil
}

// Del removes a custom tray pill by name and reports whether it existed.
func (r *TrayRegistry) Del(name string) bool {
	name = strings.TrimSpace(name)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.icons[name]; !exists {
		return false
	}
	delete(r.icons, name)
	for i, n := range r.order {
		if n == name {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	return true
}

// List returns a snapshot of all registered custom tray pills in registration
// order.
func (r *TrayRegistry) List() []TrayIcon {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]TrayIcon, 0, len(r.order))
	for _, n := range r.order {
		out = append(out, r.icons[n])
	}
	return out
}

// Handle processes one TrayIconRequest and reports whether the registry changed.
func (r *TrayRegistry) Handle(req TrayIconRequest) (resp TrayIconResponse, changed bool) {
	switch req.Op {
	case "set":
		if err := r.Set(TrayIcon{
			Name:    req.Name,
			Label:   req.Label,
			Tooltip: req.Tooltip,
			Alert:   req.Alert,
		}); err != nil {
			return TrayIconResponse{Err: err.Error()}, false
		}
		return TrayIconResponse{Icons: r.List()}, true
	case "del":
		if strings.TrimSpace(req.Name) == "" {
			return TrayIconResponse{Err: "tray: name is required"}, false
		}
		removed := r.Del(req.Name)
		return TrayIconResponse{Icons: r.List()}, removed
	case "list", "":
		return TrayIconResponse{Icons: r.List()}, false
	default:
		return TrayIconResponse{Err: "tray: unknown op " + req.Op}, false
	}
}

// Apply merges all registered custom tray pills into st, replacing any prior
// custom pills so repeated calls are idempotent.
func (r *TrayRegistry) Apply(st *BarStatus) {
	if st == nil {
		return
	}
	icons := r.List()
	// Strip previous custom pills so Apply can be called on an already-populated BarStatus.
	filtered := make([]Pill, 0, len(st.Pills)+len(icons))
	for _, p := range st.Pills {
		if !strings.HasPrefix(p.ID, CustomPillPrefix) {
			filtered = append(filtered, p)
		}
	}
	if st.Detail == nil && len(icons) > 0 {
		st.Detail = map[string][]string{}
	}
	for id := range st.Detail {
		if strings.HasPrefix(id, CustomPillPrefix) {
			delete(st.Detail, id)
		}
	}
	for _, ic := range icons {
		id := CustomPillID(ic.Name)
		filtered = append(filtered, Pill{ID: id, Label: ic.Label, Alert: ic.Alert})
		if ic.Tooltip != "" {
			st.Detail[id] = strings.Split(ic.Tooltip, "\n")
		} else {
			st.Detail[id] = []string{ic.Name + "\t" + ic.Label}
		}
	}
	st.Pills = filtered
}

func callTrayIcon(ctx context.Context, ports *ipc.Namespace, req TrayIconRequest) (TrayIconResponse, error) {
	if ports == nil {
		return TrayIconResponse{}, errors.New("tray: desktop not running (no IPC namespace)")
	}
	port, err := ipc.Lookup[TrayIconRequest, TrayIconResponse](ports, TrayIconPort)
	if err != nil {
		return TrayIconResponse{}, errors.New("tray: desktop not running (no tray.icon port)")
	}
	cctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	resp, err := port.Call(cctx, req)
	if err != nil {
		return TrayIconResponse{}, err
	}
	if resp.Err != "" {
		return resp, errors.New(resp.Err)
	}
	return resp, nil
}

// SetTrayIcon registers or updates a custom status pill on the running desktop.
func SetTrayIcon(ctx context.Context, ports *ipc.Namespace, icon TrayIcon) error {
	_, err := callTrayIcon(ctx, ports, TrayIconRequest{
		Op:      "set",
		Name:    icon.Name,
		Label:   icon.Label,
		Tooltip: icon.Tooltip,
		Alert:   icon.Alert,
	})
	return err
}

// DelTrayIcon removes a custom status pill from the running desktop.
func DelTrayIcon(ctx context.Context, ports *ipc.Namespace, name string) error {
	_, err := callTrayIcon(ctx, ports, TrayIconRequest{
		Op:   "del",
		Name: name,
	})
	return err
}

// ListTrayIcons returns the custom status pills registered on the running desktop.
func ListTrayIcons(ctx context.Context, ports *ipc.Namespace) ([]TrayIcon, error) {
	resp, err := callTrayIcon(ctx, ports, TrayIconRequest{Op: "list"})
	if err != nil {
		return nil, err
	}
	return resp.Icons, nil
}

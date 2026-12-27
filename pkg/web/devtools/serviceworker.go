package devtools

import (
	"slices"
	"strconv"
	"sync"
	"time"

	"godeep/pkg/web/content"
)

// ServiceWorker is the service workers of the browser, their registrations and what goes
// wrong in them (content/browser/devtools/protocol/service_worker_handler.cc).

func init() { Register("ServiceWorker", newServiceWorker) }

type serviceWorker struct {
	s      *Session
	on     bool
	renews bool // this session has asked for it
	stop   func()

	mu   sync.Mutex
	page *content.Page   // its tab's
	knew map[string]bool // the clients that there were when it began, nil until then
}

func newServiceWorker(s *Session) Part {
	t := &serviceWorker{s: s, page: s.page}
	return Part{Commands: Commands{
		"enable":                    t.enable,
		"disable":                   t.disable,
		"unregister":                t.scoped((*content.Page).UnregisterWorker),
		"startWorker":               t.scoped((*content.Page).StartWorker),
		"updateRegistration":        t.scoped((*content.Page).UpdateWorker),
		"skipWaiting":               t.scoped((*content.Page).SkipWaiting),
		"stopWorker":                t.stopWorker,
		"stopAllWorkers":            t.stopAll,
		"setForceUpdateOnPageLoad":  t.renew,
		"deliverPushMessage":        t.push,
		"dispatchSyncEvent":         t.sync,
		"dispatchPeriodicSyncEvent": t.periodicSync,
	}, Page: t.shows, Close: func() { t.watch(nil); t.forget() }}
}

func (t *serviceWorker) enable(*Call) (any, error) {
	if t.on {
		return nil, nil
	}
	if t.s.page == nil {
		return nil, errNoWorkers
	}
	t.on = true
	t.watch(t.s.page)
	return nil, nil
}

func (t *serviceWorker) disable(*Call) (any, error) {
	if t.on {
		t.on = false
		t.watch(nil)
		t.forget()
	}
	return nil, nil
}

// watch has the frontend told of all in p's profile, and from then on of each change.
func (t *serviceWorker) watch(p *content.Page) {
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	if p != nil {
		t.mu.Lock()
		t.knew = nil
		t.mu.Unlock()
		t.stop = p.WatchWorkers(t.changed)
	}
}

// forget ends what this session has asked for of pages.
func (t *serviceWorker) forget() {
	if t.renews && t.s.page != nil {
		t.s.page.RenewWorkers(false)
	}
	t.renews = false
}

// shows is told of the tab's page. The workers go on.
func (t *serviceWorker) shows(p *content.Page) {
	t.mu.Lock()
	t.page = p
	t.mu.Unlock()
	if !t.on || p == nil {
		return
	}
	if t.stop == nil {
		t.watch(p)
	}
}

// clients names the tabs that v controls something in. Chromium leaves out what has come
// under control by its own load since the client listens, for that has no page yet when it
// is told of (ServiceWorkerContextWatcher::OnControlleeAdded). So a page that is loaded
// again goes from the list.
func (t *serviceWorker) clients(v content.WorkerVersion) []string {
	l := []string{}
	for _, c := range v.Clients {
		if !c.There && !t.knew[c.ID] {
			continue
		}
		id := c.Tab.TabID()
		if c.Tab == t.page {
			id = t.s.FrameID()
		}
		if id != "" && !slices.Contains(l, id) {
			l = append(l, id)
		}
	}
	slices.Sort(l)
	return l
}

// changed may come from any goroutine.
func (t *serviceWorker) changed(c content.WorkerChange) {
	if c.Error != nil {
		e := c.Error
		t.s.Event("ServiceWorker.workerErrorReported", map[string]any{"errorMessage": map[string]any{
			"errorMessage": e.Message, "registrationId": strconv.Itoa(e.Registration), "versionId": strconv.Itoa(e.Version),
			"sourceURL": e.URL, "lineNumber": e.Line, "columnNumber": e.Column,
		}})
		return
	}
	first := len(c.Registrations) > 0 == (len(c.Versions) > 0) // all, or that there are none
	if len(c.Registrations) > 0 || first {
		l := []any{}
		for _, r := range c.Registrations {
			l = append(l, map[string]any{"registrationId": strconv.Itoa(r.ID), "scopeURL": r.Scope, "isDeleted": r.Deleted})
		}
		t.s.Event("ServiceWorker.workerRegistrationUpdated", map[string]any{"registrations": l})
	}
	if len(c.Versions) == 0 && !first {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.knew == nil {
		t.knew = map[string]bool{}
		for _, v := range c.Versions {
			for _, c := range v.Clients {
				t.knew[c.ID] = true
			}
		}
	}
	l := []any{}
	for _, v := range c.Versions {
		m := map[string]any{
			"versionId": strconv.Itoa(v.ID), "registrationId": strconv.Itoa(v.Registration), "scriptURL": v.URL,
			"runningStatus": v.Running, "status": v.Status, "scriptLastModified": inSeconds(v.Modified), "scriptResponseTime": inSeconds(v.Received),
			"controlledClients": t.clients(v),
		}
		if v.Target != "" {
			m["targetId"] = v.Target
		}
		l = append(l, m)
	}
	t.s.Event("ServiceWorker.workerVersionUpdated", map[string]any{"versions": l})
}

func inSeconds(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.UnixMicro()) / 1e6
}

var errNoWorkers = &Error{Code: serverError, Message: "Could not connect to the context"}

// ready reads c into v. It is an error unless the domain is on.
func (t *serviceWorker) ready(c *Call, v any) error {
	if err := c.Bind(v); err != nil {
		return err
	}
	if !t.on {
		return &Error{Code: serverError, Message: "ServiceWorker domain not enabled"}
	}
	if t.s.page == nil {
		return errNoWorkers
	}
	return nil
}

func (t *serviceWorker) scoped(do func(*content.Page, string)) Command {
	return func(c *Call) (any, error) {
		var in struct {
			ScopeURL string `json:"scopeURL"`
		}
		if err := t.ready(c, &in); err != nil {
			return nil, err
		}
		do(t.s.page, in.ScopeURL)
		return nil, nil
	}
}

func workerID(s string) (int, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, invalid("Invalid version ID")
	}
	return int(id), nil
}

func (t *serviceWorker) stopWorker(c *Call) (any, error) {
	var in struct {
		VersionID string `json:"versionId"`
	}
	if err := t.ready(c, &in); err != nil {
		return nil, err
	}
	id, err := workerID(in.VersionID)
	if err != nil {
		return nil, err
	}
	t.s.page.StopWorker(id)
	return nil, nil
}

func (t *serviceWorker) stopAll(c *Call) (any, error) {
	if err := t.ready(c, &struct{}{}); err != nil {
		return nil, err
	}
	t.s.page.StopWorkers()
	return nil, nil
}

func (t *serviceWorker) renew(c *Call) (any, error) {
	var in struct {
		On bool `json:"forceUpdateOnPageLoad"`
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	if t.s.page == nil {
		return nil, errNoWorkers
	}
	t.renews = in.On
	t.s.page.RenewWorkers(in.On)
	return nil, nil
}

// workerEvent is what the commands for events have.
type workerEvent struct {
	Origin         string `json:"origin"`
	RegistrationID string `json:"registrationId"`
	Data           string `json:"data"`
	Tag            string `json:"tag"`
	LastChance     bool   `json:"lastChance"`
}

func (t *serviceWorker) event(c *Call) (in workerEvent, id int, err error) {
	if err := t.ready(c, &in); err != nil {
		return in, 0, err
	}
	id, err = workerID(in.RegistrationID)
	return in, id, err
}

func (t *serviceWorker) push(c *Call) (any, error) {
	in, id, err := t.event(c)
	if err != nil {
		return nil, err
	}
	t.s.page.PushToWorker(in.Origin, id, in.Data)
	return nil, nil
}

func (t *serviceWorker) sync(c *Call) (any, error) {
	in, id, err := t.event(c)
	if err != nil {
		return nil, err
	}
	t.s.page.SyncWorker(in.Origin, id, in.Tag, in.LastChance)
	return nil, nil
}

func (t *serviceWorker) periodicSync(c *Call) (any, error) {
	in, id, err := t.event(c)
	if err != nil {
		return nil, err
	}
	t.s.page.PeriodicSyncWorker(in.Origin, id, in.Tag)
	return nil, nil
}

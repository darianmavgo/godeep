package devtools

import (
	"slices"
	"strconv"

	"godeep/pkg/web/content"
)

// BackgroundService is what service workers have done in the background while it was
// recorded (content/browser/devtools/protocol/background_service_handler.cc). Gomium has
// push, sync and periodic sync events only as the developer tools send them, and no
// background fetches, notifications of workers or payment handlers, so nothing comes of those.

func init() { Register("BackgroundService", newBackgroundService) }

var backgroundServices = []string{"backgroundFetch", "backgroundSync", "pushMessaging", "notifications", "paymentHandler", "periodicBackgroundSync"}

type backgroundService struct {
	s  *Session
	on map[string]func() // what ends the watching of a service
}

type backgroundEvent struct {
	Timestamp    float64    `json:"timestamp"`
	Origin       string     `json:"origin"`
	Registration string     `json:"serviceWorkerRegistrationId"`
	Service      string     `json:"service"`
	Name         string     `json:"eventName"`
	Instance     string     `json:"instanceId"`
	Metadata     []metadata `json:"eventMetadata"`
	StorageKey   string     `json:"storageKey"`
}

type metadata struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func newBackgroundService(s *Session) Part {
	b := &backgroundService{s: s, on: map[string]func(){}}
	of := func(do func(service string, record bool)) Command {
		return func(c *Call) (any, error) {
			var in struct {
				Service string `json:"service"`
				Record  bool   `json:"shouldRecord"`
			}
			if err := c.Bind(&in); err != nil {
				return nil, err
			}
			if !slices.Contains(backgroundServices, in.Service) {
				return nil, invalid("Invalid service name")
			}
			if s.page == nil {
				return nil, &Error{Code: serverError, Message: "Background services are not available for this target"}
			}
			do(in.Service, in.Record)
			return nil, nil
		}
	}
	return Part{
		Commands: Commands{
			"startObserving": of(func(service string, _ bool) { b.start(service) }),
			"stopObserving":  of(func(service string, _ bool) { b.end(service) }),
			"setRecording":   of(func(service string, record bool) { s.page.RecordBackground(service, record) }),
			"clearEvents":    of(func(service string, _ bool) { s.page.ClearBackground(service) }),
		},
		Close: func() {
			for service := range b.on {
				b.end(service)
			}
		},
	}
}

func (b *backgroundService) start(service string) {
	if b.on[service] != nil {
		return
	}
	b.on[service] = b.s.page.WatchBackground(service, func(recording bool) {
		b.s.Event("BackgroundService.recordingStateChanged", map[string]any{"isRecording": recording, "service": service})
	}, func(e content.BackgroundEvent) {
		out := backgroundEvent{Timestamp: float64(e.Time.UnixMicro()) / 1e6, Origin: content.OriginOf(e.Key) + "/", Registration: strconv.Itoa(e.Registration),
			Service: e.Service, Name: e.Name, Instance: e.Instance, Metadata: []metadata{}, StorageKey: e.Key}
		for _, m := range e.Metadata {
			out.Metadata = append(out.Metadata, metadata{m[0], m[1]})
		}
		b.s.Event("BackgroundService.backgroundServiceEventReceived", map[string]any{"backgroundServiceEvent": out})
	})
}

func (b *backgroundService) end(service string) {
	if stop := b.on[service]; stop != nil {
		stop()
		delete(b.on, service)
	}
}

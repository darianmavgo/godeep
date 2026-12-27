// Package clock provides clocks, countdown timers, a stopwatch, and a
// Monday-first calendar with persistent events backed by pkg/settings.
package clock

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"godeep/pkg/settings"
)

const (
	settingsNS        = "clock"
	settingsEventsKey = "events"
)

// Event represents a calendar event stored in godeep.db.
type Event struct {
	ID    int    `json:"id"`
	Date  string `json:"date"`           // YYYY-MM-DD
	Time  string `json:"time,omitempty"` // optional HH:MM
	Title string `json:"title"`
}

// EventStore manages calendar events in memory and optionally persists them
// to a pkg/settings Store (godeep.db).
type EventStore struct {
	store  *settings.Store
	events []Event
	nextID int
}

// NewEventStore creates an EventStore. If store is non-nil, Load/Save persist
// events in godeep.db under namespace "clock".
func NewEventStore(store *settings.Store) *EventStore {
	return &EventStore{
		store:  store,
		nextID: 1,
	}
}

// Load reads persisted events from the settings store if configured.
func (es *EventStore) Load(ctx context.Context) error {
	if es.store == nil {
		return nil
	}
	var list []Event
	ok, err := es.store.Get(ctx, settingsNS, settingsEventsKey, &list)
	if err != nil {
		return err
	}
	if !ok {
		es.events = nil
		es.nextID = 1
		return nil
	}
	es.events = list
	maxID := 0
	for _, ev := range es.events {
		if ev.ID > maxID {
			maxID = ev.ID
		}
	}
	es.nextID = maxID + 1
	return nil
}

// Save writes the current events slice to the settings store if configured.
func (es *EventStore) Save(ctx context.Context) error {
	if es.store == nil {
		return nil
	}
	return es.store.Put(ctx, settingsNS, settingsEventsKey, es.events)
}

// List returns a sorted copy of all events (by Date, Time, ID).
func (es *EventStore) List() []Event {
	out := make([]Event, len(es.events))
	copy(out, es.events)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		if out[i].Time != out[j].Time {
			return out[i].Time < out[j].Time
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ListByDate returns all events matching date (YYYY-MM-DD).
func (es *EventStore) ListByDate(date string) []Event {
	var out []Event
	for _, ev := range es.List() {
		if ev.Date == date {
			out = append(out, ev)
		}
	}
	return out
}

// Add validates and appends a new event, persisting it if a settings store is set.
func (es *EventStore) Add(ctx context.Context, date, title, eventTime string) (Event, error) {
	date = strings.TrimSpace(date)
	title = strings.TrimSpace(title)
	eventTime = strings.TrimSpace(eventTime)
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return Event{}, fmt.Errorf("invalid date %q (want YYYY-MM-DD)", date)
	}
	if title == "" {
		return Event{}, errors.New("event title must not be empty")
	}
	ev := Event{
		ID:    es.nextID,
		Date:  date,
		Time:  eventTime,
		Title: title,
	}
	es.nextID++
	es.events = append(es.events, ev)
	if err := es.Save(ctx); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// Remove deletes the event with the given ID, returning false if not found.
func (es *EventStore) Remove(ctx context.Context, id int) (bool, error) {
	idx := -1
	for i, ev := range es.events {
		if ev.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	es.events = append(es.events[:idx], es.events[idx+1:]...)
	if err := es.Save(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// MonthGrid returns a Monday-first calendar grid for the given year and month.
// Each row has 7 entries (Mon..Sun); 0 represents padding outside the month.
func MonthGrid(year int, month time.Month) [][]int {
	first := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	daysInMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	// Convert Go Weekday (Sun=0..Sat=6) to Monday-first (Mon=0..Sun=6).
	offset := (int(first.Weekday()) + 6) % 7

	var weeks [][]int
	week := make([]int, 7)
	col := offset
	for day := 1; day <= daysInMonth; day++ {
		week[col] = day
		col++
		if col == 7 {
			weeks = append(weeks, week)
			week = make([]int, 7)
			col = 0
		}
	}
	if col > 0 {
		weeks = append(weeks, week)
	}
	return weeks
}

// FormatCalendar renders a Monday-first plain-text month calendar.
func FormatCalendar(year int, month time.Month, today time.Time) string {
	var sb strings.Builder
	title := fmt.Sprintf("%s %d", month.String(), year)
	if pad := (20 - len(title)) / 2; pad > 0 {
		sb.WriteString(strings.Repeat(" ", pad))
	}
	sb.WriteString(title)
	sb.WriteByte('\n')
	sb.WriteString("Mo Tu We Th Fr Sa Su\n")

	grid := MonthGrid(year, month)
	for _, week := range grid {
		for col, day := range week {
			if col > 0 {
				sb.WriteByte(' ')
			}
			if day == 0 {
				sb.WriteString("  ")
			} else if !today.IsZero() && today.Year() == year && today.Month() == month && today.Day() == day {
				fmt.Fprintf(&sb, "%2d", day)
			} else {
				fmt.Fprintf(&sb, "%2d", day)
			}
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// Stopwatch tracks elapsed time with start, stop, lap, and reset.
type Stopwatch struct {
	running bool
	started time.Time
	accum   time.Duration
	laps    []time.Duration
}

func (s *Stopwatch) Start(now time.Time) {
	if s.running {
		return
	}
	s.running = true
	s.started = now
}

func (s *Stopwatch) Stop(now time.Time) {
	if !s.running {
		return
	}
	if d := now.Sub(s.started); d > 0 {
		s.accum += d
	}
	s.running = false
}

func (s *Stopwatch) Lap(now time.Time) time.Duration {
	el := s.Elapsed(now)
	s.laps = append(s.laps, el)
	return el
}

func (s *Stopwatch) Reset() {
	s.running = false
	s.accum = 0
	s.laps = nil
}

func (s *Stopwatch) Running() bool { return s.running }

func (s *Stopwatch) Elapsed(now time.Time) time.Duration {
	if !s.running {
		return s.accum
	}
	if d := now.Sub(s.started); d > 0 {
		return s.accum + d
	}
	return s.accum
}

func (s *Stopwatch) Laps() []time.Duration {
	out := make([]time.Duration, len(s.laps))
	copy(out, s.laps)
	return out
}

// Timer is a countdown timer with start, pause, reset, remaining, and expired.
type Timer struct {
	initial   time.Duration
	remaining time.Duration
	running   bool
	started   time.Time
}

func NewTimer(d time.Duration) *Timer {
	if d < 0 {
		d = 0
	}
	return &Timer{initial: d, remaining: d}
}

func (t *Timer) SetDuration(d time.Duration) {
	if d < 0 {
		d = 0
	}
	t.initial = d
	t.remaining = d
	t.running = false
}

func (t *Timer) Start(now time.Time) {
	if t.running || t.remaining <= 0 {
		return
	}
	t.running = true
	t.started = now
}

func (t *Timer) Pause(now time.Time) {
	if !t.running {
		return
	}
	t.remaining = t.Remaining(now)
	t.running = false
}

func (t *Timer) Reset() {
	t.running = false
	t.remaining = t.initial
}

func (t *Timer) Running() bool { return t.running }

func (t *Timer) Remaining(now time.Time) time.Duration {
	if !t.running {
		return t.remaining
	}
	rem := t.remaining - now.Sub(t.started)
	if rem < 0 {
		return 0
	}
	return rem
}

func (t *Timer) Expired(now time.Time) bool {
	return t.initial > 0 && t.Remaining(now) == 0
}

// FormatDuration formats a duration as HH:MM:SS.t (tenths of a second).
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalTenths := int64(d / (100 * time.Millisecond))
	tenths := totalTenths % 10
	totalSecs := totalTenths / 10
	secs := totalSecs % 60
	mins := (totalSecs / 60) % 60
	hours := totalSecs / 3600
	return fmt.Sprintf("%02d:%02d:%02d.%d", hours, mins, secs, tenths)
}

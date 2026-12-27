// Package cron implements a 5-field crontab parser, job store backed by
// pkg/settings (godeep.db), and the built-in `cron` CLI scheduler.
package cron

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule represents a parsed 5-field crontab expression.
type Schedule struct {
	minute   [60]bool
	hour     [24]bool
	dom      [32]bool // 1..31
	month    [13]bool // 1..12
	dow      [7]bool  // 0=Sun..6=Sat
	domStar  bool
	dowStar  bool
}

// Parse parses a standard 5-field crontab expression or @hourly/@daily/@weekly/@monthly alias.
func Parse(expr string) (Schedule, error) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return Schedule{}, errors.New("cron: empty expression")
	}
	switch strings.ToLower(s) {
	case "@hourly":
		s = "0 * * * *"
	case "@daily", "@midnight":
		s = "0 0 * * *"
	case "@weekly":
		s = "0 0 * * 0"
	case "@monthly":
		s = "0 0 1 * *"
	case "@yearly", "@annually":
		s = "0 0 1 1 *"
	}

	fields := strings.Fields(s)
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("cron: expected 5 fields, got %d in %q", len(fields), expr)
	}

	var sc Schedule
	if err := parseField(fields[0], 0, 59, sc.minute[:]); err != nil {
		return Schedule{}, fmt.Errorf("cron minute: %w", err)
	}
	if err := parseField(fields[1], 0, 23, sc.hour[:]); err != nil {
		return Schedule{}, fmt.Errorf("cron hour: %w", err)
	}
	sc.domStar = fields[2] == "*"
	if err := parseField(fields[2], 1, 31, sc.dom[:]); err != nil {
		return Schedule{}, fmt.Errorf("cron day-of-month: %w", err)
	}
	if err := parseField(fields[3], 1, 12, sc.month[:]); err != nil {
		return Schedule{}, fmt.Errorf("cron month: %w", err)
	}
	sc.dowStar = fields[4] == "*"
	var dowBuf [8]bool // allow 0..7 where 7 == Sunday (0)
	if err := parseField(fields[4], 0, 7, dowBuf[:]); err != nil {
		return Schedule{}, fmt.Errorf("cron day-of-week: %w", err)
	}
	for i := 0; i < 7; i++ {
		sc.dow[i] = dowBuf[i]
	}
	if dowBuf[7] {
		sc.dow[0] = true
	}
	return sc, nil
}

func parseField(field string, minVal, maxVal int, dst []bool) error {
	if field == "" {
		return errors.New("empty field")
	}
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return fmt.Errorf("empty list element in %q", field)
		}
		step := 1
		rangePart := part
		if base, stepStr, ok := strings.Cut(part, "/"); ok {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return fmt.Errorf("invalid step %q", part)
			}
			step = n
			rangePart = base
		}

		var lo, hi int
		if rangePart == "*" {
			lo, hi = minVal, maxVal
		} else if aStr, bStr, ok := strings.Cut(rangePart, "-"); ok {
			a, err1 := strconv.Atoi(aStr)
			b, err2 := strconv.Atoi(bStr)
			if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
				return fmt.Errorf("invalid range %q (bounds %d..%d)", part, minVal, maxVal)
			}
			lo, hi = a, b
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil || v < minVal || v > maxVal {
				return fmt.Errorf("invalid value %q (bounds %d..%d)", part, minVal, maxVal)
			}
			if strings.Contains(part, "/") {
				lo, hi = v, maxVal
			} else {
				lo, hi = v, v
			}
		}

		for v := lo; v <= hi; v += step {
			dst[v] = true
		}
	}
	return nil
}

// Matches reports whether t falls on this schedule (at minute resolution).
func (s Schedule) Matches(t time.Time) bool {
	if !s.minute[t.Minute()] || !s.hour[t.Hour()] || !s.month[int(t.Month())] {
		return false
	}
	domMatch := s.dom[t.Day()]
	dowMatch := s.dow[int(t.Weekday())]
	if !s.domStar && !s.dowStar {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// Next returns the next time strictly after `after` that matches the schedule,
// or the zero time if no match exists within 8 years (e.g. impossible date like Feb 31).
func (s Schedule) Next(after time.Time) time.Time {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(8, 0, 0)

	for t.Before(limit) {
		if !s.month[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		domMatch := s.dom[t.Day()]
		dowMatch := s.dow[int(t.Weekday())]
		dayOK := domMatch && dowMatch
		if !s.domStar && !s.dowStar {
			dayOK = domMatch || dowMatch
		}
		if !dayOK {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !s.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !s.minute[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

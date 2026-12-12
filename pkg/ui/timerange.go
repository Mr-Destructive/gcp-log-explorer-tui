package ui

import (
	"fmt"
	"strings"
	"time"
)

// TimeRange is either a sliding window ending now (Last > 0) or a fixed
// From..To range. A zero To means "until now".
type TimeRange struct {
	Last     time.Duration
	From, To time.Time
}

type preset struct {
	label string
	d     time.Duration
}

var presets = []preset{
	{"Last 5 minutes", 5 * time.Minute},
	{"Last 15 minutes", 15 * time.Minute},
	{"Last 1 hour", time.Hour},
	{"Last 6 hours", 6 * time.Hour},
	{"Last 24 hours", 24 * time.Hour},
	{"Last 7 days", 7 * 24 * time.Hour},
	{"Last 30 days", 30 * 24 * time.Hour},
}

// DefaultRange is what a first run shows.
var DefaultRange = TimeRange{Last: time.Hour}

// Bounds returns the start and (possibly zero) end of the range.
func (r TimeRange) Bounds(now time.Time) (time.Time, time.Time) {
	if r.Last > 0 {
		return now.Add(-r.Last), time.Time{}
	}
	return r.From, r.To
}

// Span is the length of the range, used to decide whether to show dates.
func (r TimeRange) Span(now time.Time) time.Duration {
	from, to := r.Bounds(now)
	if to.IsZero() {
		to = now
	}
	return to.Sub(from)
}

// Label is a short description for the header.
func (r TimeRange) Label(local bool) string {
	if r.Last > 0 {
		for _, p := range presets {
			if p.d == r.Last {
				return p.label
			}
		}
		return "Last " + shortDuration(r.Last)
	}
	f := func(t time.Time) string {
		if local {
			t = t.Local()
		} else {
			t = t.UTC()
		}
		return t.Format("01-02 15:04")
	}
	if r.To.IsZero() {
		return "Since " + f(r.From)
	}
	return f(r.From) + " to " + f(r.To)
}

func shortDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// Filter returns the timestamp clause for the range.
func (r TimeRange) Filter(now time.Time) string {
	from, to := r.Bounds(now)
	clause := fmt.Sprintf(`timestamp>="%s"`, from.UTC().Format(time.RFC3339))
	if !to.IsZero() {
		clause += fmt.Sprintf(` AND timestamp<="%s"`, to.UTC().Format(time.RFC3339))
	}
	return clause
}

// parseTimeInput accepts the formats people type: relative ("30m", "2h",
// "3d", optionally with a leading '-' or trailing " ago"), "now", RFC 3339,
// "2006-01-02 15:04[:05]", "2006-01-02" and "15:04" (today). Times without
// a zone are read in loc.
func parseTimeInput(s string, now time.Time, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "now") {
		return now, nil
	}
	rel := strings.TrimSuffix(strings.TrimPrefix(s, "-"), " ago")
	if d, ok := parseRelative(rel); ok {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			n := now.In(loc)
			return time.Date(n.Year(), n.Month(), n.Day(), t.Hour(), t.Minute(), t.Second(), 0, loc), nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot read %q; try 2h, 2026-12-01 09:30 or 14:00", s)
}

func parseRelative(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return 0, false
	}
	unit := s[len(s)-1]
	var n int
	if _, err := fmt.Sscanf(s[:len(s)-1], "%d", &n); err != nil || n <= 0 || fmt.Sprint(n) != s[:len(s)-1] {
		return 0, false
	}
	switch unit {
	case 's':
		return time.Duration(n) * time.Second, true
	case 'm':
		return time.Duration(n) * time.Minute, true
	case 'h':
		return time.Duration(n) * time.Hour, true
	case 'd':
		return time.Duration(n) * 24 * time.Hour, true
	case 'w':
		return time.Duration(n) * 7 * 24 * time.Hour, true
	}
	return 0, false
}

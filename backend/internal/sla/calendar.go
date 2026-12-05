// Package sla implements business-hours calendars and SLA timers.
package sla

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Window is one recurring working window; Days use time.Weekday numbering (0 = Sunday).
type Window struct {
	Days  []int  `json:"days"`
	Start string `json:"start"` // "09:00"
	End   string `json:"end"`   // "17:30"
}

type span struct{ start, end int } // minutes since local midnight

// Calendar converts between wall-clock and "business" time. A nil *Calendar is
// 24x7, so callers never special-case it.
type Calendar struct {
	loc  *time.Location
	days [7][]span
}

func NewCalendar(tz string, windows []Window) (*Calendar, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q", tz)
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("at least one window is required")
	}
	c := &Calendar{loc: loc}
	for _, w := range windows {
		s, err1 := parseHM(w.Start)
		e, err2 := parseHM(w.End)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("window times must be HH:MM")
		}
		if e <= s {
			return nil, fmt.Errorf("window end must be after start")
		}
		if len(w.Days) == 0 {
			return nil, fmt.Errorf("window needs at least one day")
		}
		for _, d := range w.Days {
			if d < 0 || d > 6 {
				return nil, fmt.Errorf("days must be 0 (Sunday) to 6 (Saturday)")
			}
			c.days[d] = append(c.days[d], span{s, e})
		}
	}
	for d := range c.days {
		sort.Slice(c.days[d], func(i, j int) bool { return c.days[d][i].start < c.days[d][j].start })
		// Reject overlaps so Between/Add never double count.
		for i := 1; i < len(c.days[d]); i++ {
			if c.days[d][i].start < c.days[d][i-1].end {
				return nil, fmt.Errorf("overlapping windows on day %d", d)
			}
		}
	}
	return c, nil
}

// ParseCalendar builds a calendar from its stored form.
func ParseCalendar(tz string, windows json.RawMessage) (*Calendar, error) {
	var ws []Window
	if err := json.Unmarshal(windows, &ws); err != nil {
		return nil, err
	}
	return NewCalendar(tz, ws)
}

func parseHM(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, err
	}
	return t.Hour()*60 + t.Minute(), nil
}

const maxScanDays = 366 * 5

func at(day time.Time, minutes int, loc *time.Location) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), minutes/60, minutes%60, 0, 0, loc)
}

// Add returns the instant reached after consuming d of business time from `from`.
func (c *Calendar) Add(from time.Time, d time.Duration) time.Time {
	if c == nil || d <= 0 {
		return from.Add(max(d, 0))
	}
	t := from.In(c.loc)
	remaining := d
	for i := 0; i < maxScanDays; i++ {
		for _, sp := range c.days[t.Weekday()] {
			s, e := at(t, sp.start, c.loc), at(t, sp.end, c.loc)
			if !t.Before(e) {
				continue
			}
			if t.Before(s) {
				t = s
			}
			if avail := e.Sub(t); remaining <= avail {
				return t.Add(remaining)
			} else {
				remaining -= avail
				t = e
			}
		}
		t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, c.loc)
	}
	return t
}

// Between returns the business time elapsed between a and b.
func (c *Calendar) Between(a, b time.Time) time.Duration {
	if !b.After(a) {
		return 0
	}
	if c == nil {
		return b.Sub(a)
	}
	var total time.Duration
	t := a.In(c.loc)
	end := b.In(c.loc)
	for i := 0; i < maxScanDays && t.Before(end); i++ {
		for _, sp := range c.days[t.Weekday()] {
			s, e := at(t, sp.start, c.loc), at(t, sp.end, c.loc)
			lo, hi := s, e
			if t.After(lo) {
				lo = t
			}
			if end.Before(hi) {
				hi = end
			}
			if hi.After(lo) {
				total += hi.Sub(lo)
			}
		}
		t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, c.loc)
	}
	return total
}

// Package window parses maintenance windows: the weekly times at which updates
// may be applied, such as "Mon-Fri 02:00-05:00; Sat,Sun 00:00-08:00".
package window

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Window is a set of weekly time ranges. The zero value is always open.
type Window struct {
	spec  string
	rules []rule
}

type rule struct {
	days       [7]bool // indexed by time.Weekday
	start, end int     // minutes after midnight; end may be 1440
}

var dayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// Parse reads a window. Ranges are separated by ";". Each is an optional list
// of days ("Mon", "Mon-Fri", "Fri-Mon", "Sat,Sun"; every day when omitted)
// followed by "HH:MM-HH:MM". A range ending at or before its start runs past
// midnight and belongs to the day it starts on. An empty spec is always open.
func Parse(spec string) (Window, error) {
	w := Window{spec: strings.TrimSpace(spec)}
	if w.spec == "" {
		return w, nil
	}
	for _, part := range strings.Split(w.spec, ";") {
		r, err := parseRule(strings.TrimSpace(part))
		if err != nil {
			return Window{}, fmt.Errorf("window %q: %w", spec, err)
		}
		w.rules = append(w.rules, r)
	}
	return w, nil
}

func parseRule(s string) (rule, error) {
	var r rule
	fields := strings.Fields(s)
	switch len(fields) {
	case 1:
		for d := range r.days {
			r.days[d] = true
		}
	case 2:
		if err := parseDays(fields[0], &r.days); err != nil {
			return r, err
		}
	default:
		return r, fmt.Errorf("%q: want [DAYS] HH:MM-HH:MM", s)
	}
	from, to, ok := strings.Cut(fields[len(fields)-1], "-")
	if !ok {
		return r, fmt.Errorf("%q: want HH:MM-HH:MM", fields[len(fields)-1])
	}
	var err error
	if r.start, err = parseClock(from, false); err != nil {
		return r, err
	}
	if r.end, err = parseClock(to, true); err != nil {
		return r, err
	}
	if r.start == r.end {
		return r, fmt.Errorf("%q is empty", fields[len(fields)-1])
	}
	return r, nil
}

func parseDays(s string, days *[7]bool) error {
	for _, item := range strings.Split(s, ",") {
		from, to, isRange := strings.Cut(item, "-")
		first, ok := dayNames[strings.ToLower(from)]
		if !ok {
			return fmt.Errorf("unknown day %q", from)
		}
		last := first
		if isRange {
			if last, ok = dayNames[strings.ToLower(to)]; !ok {
				return fmt.Errorf("unknown day %q", to)
			}
		}
		for d := first; ; d = (d + 1) % 7 {
			days[d] = true
			if d == last {
				break
			}
		}
	}
	return nil
}

// parseClock reads HH:MM as minutes after midnight. 24:00 is only valid as an
// end.
func parseClock(s string, end bool) (int, error) {
	hh, mm, ok := strings.Cut(s, ":")
	h, herr := strconv.Atoi(hh)
	m, merr := strconv.Atoi(mm)
	if !ok || herr != nil || merr != nil || len(mm) != 2 || h < 0 || m < 0 || m > 59 || h > 24 || (h == 24 && (m != 0 || !end)) {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	return h*60 + m, nil
}

// String returns the spec the window was parsed from.
func (w Window) String() string { return w.spec }

// Always reports whether the window places no restriction.
func (w Window) Always() bool { return len(w.rules) == 0 }

// Contains reports whether t falls inside the window, in t's location.
func (w Window) Contains(t time.Time) bool {
	if w.Always() {
		return true
	}
	for _, r := range w.rules {
		for _, o := range r.occurrences(t, 1) {
			if !t.Before(o[0]) && t.Before(o[1]) {
				return true
			}
		}
	}
	return false
}

// Next returns t if the window is open at t, and otherwise when it next opens.
func (w Window) Next(t time.Time) time.Time {
	if w.Contains(t) {
		return t
	}
	var next time.Time
	for _, r := range w.rules {
		for _, o := range r.occurrences(t, 8) {
			if o[0].After(t) && (next.IsZero() || o[0].Before(next)) {
				next = o[0]
			}
		}
	}
	return next
}

// occurrences lists the [start, end) intervals of r on the day before t and
// the following days, in t's location. Clock times that a daylight saving
// change skips are moved forward by the normalisation of time.Date.
func (r rule) occurrences(t time.Time, days int) [][2]time.Time {
	y, m, d := t.Date()
	var out [][2]time.Time
	for i := -1; i <= days; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, t.Location())
		if !r.days[day.Weekday()] {
			continue
		}
		end := r.end
		if end <= r.start {
			end += 24 * 60 // past midnight
		}
		at := func(min int) time.Time {
			return time.Date(day.Year(), day.Month(), day.Day(), min/60, min%60, 0, 0, t.Location())
		}
		out = append(out, [2]time.Time{at(r.start), at(end)})
	}
	return out
}

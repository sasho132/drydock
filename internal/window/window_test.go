package window

import (
	"testing"
	"time"
)

func at(t *testing.T, s string, loc *time.Location) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("Mon 2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func must(t *testing.T, spec string) Window {
	t.Helper()
	w, err := Parse(spec)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestParseErrors(t *testing.T) {
	for _, spec := range []string{
		"02:00", "2-5", "Mon", "Funday 02:00-03:00", "Mon-Fun 02:00-03:00", "Mon Tue 02:00-03:00",
		"25:00-26:00", "02:60-03:00", "02:00-02:00", "24:00-01:00", "02:00-24:01", "2:0-3:00",
		"Mon 02:00-03:00;", "-01:00-02:00",
	} {
		if _, err := Parse(spec); err == nil {
			t.Errorf("Parse(%q) succeeded", spec)
		}
	}
}

func TestContainsAndNext(t *testing.T) {
	utc := time.UTC
	tests := []struct {
		spec, now string
		open      bool
		next      string // when closed
	}{
		{"", "Wed 2026-12-02 12:00", true, ""},
		{"02:00-05:00", "Wed 2026-12-02 02:00", true, ""},
		{"02:00-05:00", "Wed 2026-12-02 05:00", false, "Thu 2026-12-03 02:00"},
		{"02:00-05:00", "Wed 2026-12-02 01:59", false, "Wed 2026-12-02 02:00"},
		{"Mon-Fri 02:00-05:00", "Fri 2026-12-04 06:00", false, "Mon 2026-12-07 02:00"},
		{"Mon-Fri 02:00-05:00", "Sat 2026-12-05 03:00", false, "Mon 2026-12-07 02:00"},
		// Past midnight: belongs to the day it starts on.
		{"Fri 22:00-02:00", "Sat 2026-12-05 01:30", true, ""},
		{"Fri 22:00-02:00", "Fri 2026-12-04 01:30", false, "Fri 2026-12-04 22:00"},
		{"Fri 22:00-02:00", "Sat 2026-12-05 02:00", false, "Fri 2026-12-11 22:00"},
		{"Sat 00:00-24:00", "Sat 2026-12-05 23:59", true, ""},
		{"Fri-Mon 03:00-04:00", "Tue 2026-12-01 03:30", false, "Fri 2026-12-04 03:00"},
		{"fri-MON 03:00-04:00", "Sun 2026-12-06 03:30", true, ""},
		{"Sat,Sun 00:00-08:00; Mon-Fri 02:00-05:00", "Sun 2026-12-06 09:00", false, "Mon 2026-12-07 02:00"},
		{"Sat,Sun 00:00-08:00; Mon-Fri 02:00-05:00", "Fri 2026-12-04 23:00", false, "Sat 2026-12-05 00:00"},
	}
	for _, tt := range tests {
		w := must(t, tt.spec)
		now := at(t, tt.now, utc)
		if got := w.Contains(now); got != tt.open {
			t.Errorf("%q at %s: open = %v", tt.spec, tt.now, got)
		}
		want := now
		if !tt.open {
			want = at(t, tt.next, utc)
		}
		if got := w.Next(now); !got.Equal(want) {
			t.Errorf("%q at %s: next = %s, want %s", tt.spec, tt.now, got.Format("Mon 2006-01-02 15:04"), want.Format("Mon 2006-01-02 15:04"))
		}
	}
}

func TestDaylightSavingTime(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	// 2027-03-28 skips 02:00-03:00, and 2027-10-31 repeats it.
	w := must(t, "02:00-04:00")
	spring := at(t, "Sat 2027-03-27 12:00", berlin)
	if next := w.Next(spring); next.Hour() != 3 || next.Day() != 28 {
		t.Errorf("spring forward: next = %s", next)
	}
	if !w.Contains(at(t, "Sun 2027-03-28 03:30", berlin)) {
		t.Error("spring forward: closed during the shortened window")
	}
	// 02:00 happens twice; Go does not promise which one time.Date picks, so
	// the window opens at either and lasts until 04:00.
	fall := at(t, "Sun 2027-10-31 01:00", berlin)
	open := w.Next(fall)
	if wait := open.Sub(fall); open.Hour() != 2 || (wait != time.Hour && wait != 2*time.Hour) {
		t.Errorf("fall back: opens at %s, after %s", open, wait)
	}
	closes := at(t, "Sun 2027-10-31 04:00", berlin)
	if !w.Contains(closes.Add(-time.Minute)) || w.Contains(closes) {
		t.Error("fall back: must stay open until 04:00")
	}
}

func TestNextIsAlwaysInsideTheWindow(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	w := must(t, "Tue,Thu 23:30-00:15; Sun 06:00-06:01")
	for t0 := at(t, "Mon 2027-03-22 00:00", berlin); t0.Before(at(t, "Mon 2027-04-05 00:00", berlin)); t0 = t0.Add(7 * time.Minute) {
		next := w.Next(t0)
		if next.Before(t0) || !w.Contains(next) || next.Sub(t0) > 7*24*time.Hour {
			t.Fatalf("Next(%s) = %s", t0, next)
		}
		if next.After(t0) && w.Contains(next.Add(-time.Minute)) {
			t.Fatalf("Next(%s) = %s is not the opening", t0, next)
		}
	}
}

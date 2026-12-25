package livewire

import (
	"slices"
	"time"

	"cugachat/internal/store"
)

// schedule says when refreshes happen: every interval, counted from the end
// of the quiet hours each day, so the times are the same every day.
type schedule struct {
	interval             time.Duration
	quietStart, quietEnd int // hours; the same twice = no quiet hours
}

func scheduleOf(sys store.SystemSettings) schedule {
	if !slices.Contains(store.LiveIntervals, sys.LiveIntervalMinutes) {
		sys.LiveIntervalMinutes = store.DefaultSystemSettings().LiveIntervalMinutes // slots needs one that works
	}
	return schedule{time.Duration(sys.LiveIntervalMinutes) * time.Minute, sys.LiveQuietStart, sys.LiveQuietEnd}
}

// quiet reports whether t is in the quiet hours.
func (c schedule) quiet(t time.Time) bool {
	h := t.Hour()
	if c.quietStart <= c.quietEnd {
		return h >= c.quietStart && h < c.quietEnd
	}
	return h >= c.quietStart || h < c.quietEnd
}

// slots lists the refresh times of the day that starts when the quiet hours
// end on t's date, offset by days.
func (c schedule) slots(t time.Time, days int) []time.Time {
	// As clock times, so they don't move when daylight saving does.
	at := func(m int) time.Time {
		return time.Date(t.Year(), t.Month(), t.Day()+days, c.quietEnd, m, 0, 0, t.Location())
	}
	// Clocks that go forward may skip the hour in which the quiet ones end.
	// For Go, that hour is then the one before.
	first := at(0)
	for m := 0; c.quiet(first) && m < 3*60; m += 30 {
		first = first.Add(30 * time.Minute)
	}
	out := []time.Time{first}
	for m := int(c.interval.Minutes()); m < 24*60; m += int(c.interval.Minutes()) {
		s := at(m)
		if !s.After(first) {
			continue
		}
		if c.quiet(s) {
			break // the rest of the day is quiet too
		}
		out = append(out, s)
	}
	return out
}

// last is the latest refresh time up to now.
func (c schedule) last(now time.Time) time.Time {
	var last time.Time
	for days := -1; days <= 0; days++ {
		for _, s := range c.slots(now, days) {
			if !s.After(now) {
				last = s
			}
		}
	}
	return last
}

// next is the first refresh time after now.
func (c schedule) next(now time.Time) time.Time {
	for days := -1; ; days++ {
		for _, s := range c.slots(now, days) {
			if s.After(now) {
				return s
			}
		}
	}
}

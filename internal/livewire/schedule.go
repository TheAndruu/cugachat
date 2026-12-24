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
	c := schedule{time.Duration(sys.LiveIntervalMinutes) * time.Minute, sys.LiveQuietStart, sys.LiveQuietEnd}
	if !slices.Contains(store.LiveIntervals, sys.LiveIntervalMinutes) {
		c.interval = 2 * time.Hour
	}
	return c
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
	var out []time.Time
	for m := 0; m < 24*60; m += int(c.interval.Minutes()) {
		// As clock times, so they don't move when daylight saving does.
		s := time.Date(t.Year(), t.Month(), t.Day()+days, c.quietEnd, m, 0, 0, t.Location())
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

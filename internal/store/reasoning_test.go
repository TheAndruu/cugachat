package store

import "testing"

func TestEffortFor(t *testing.T) {
	cases := []struct{ mode, req, want string }{
		{ReasoningNone, "high", ""},
		{ReasoningNone, "none", ""},
		{ReasoningEffort, "low", "low"},
		{ReasoningEffort, "high", "high"},
		{ReasoningEffort, "none", "low"}, // can't be turned off: lowest instead
		{ReasoningEffort, "", "low"},     // unset: lowest
		{ReasoningToggle, "none", "none"},
		{ReasoningToggle, "medium", "medium"},
		{ReasoningToggle, "", "none"},
		{ReasoningToggle, "bogus", "none"},
	}
	for _, c := range cases {
		m := &Model{Reasoning: c.mode}
		if got := m.EffortFor(c.req); got != c.want {
			t.Errorf("mode %q, requested %q: got %q, want %q", c.mode, c.req, got, c.want)
		}
	}
}

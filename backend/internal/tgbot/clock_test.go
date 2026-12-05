package tgbot

import (
	"context"
	"testing"
	"time"
)

// Season 2: each half is shown from 0 — the 2nd half runs 0–20, not 20–40.
func TestPerHalfClock(t *testing.T) {
	now := time.Now()
	started := now.Add(-6*time.Minute - 5*time.Second)
	m := &match{Status: "live", Period: "2H", HalfMinutes: 20, ClockOffsetSec: 20 * 60, ClockStartedAt: &started}
	if got := mmss(m, now); got != "06:05" {
		t.Errorf("2nd half clock: %s", got)
	}
	if min, _, label := clock(context.Background(), m, now); min != 27 || label != "7′" {
		t.Errorf("2nd half minute: stored %d shown %q", min, label)
	}
	for stored, shown := range map[int]int{5: 5, 20: 20, 21: 1, 40: 20, 45: 5} {
		if got := m.showMin(stored); got != shown {
			t.Errorf("showMin(%d) = %d, want %d", stored, got, shown)
		}
	}
	// the 45-minute halves keep the usual numbers
	old := &match{Status: "live", Period: "2H", HalfMinutes: 45, ClockOffsetSec: 45 * 60, ClockStartedAt: &started}
	if got := mmss(old, now); got != "51:05" || old.showMin(52) != 52 {
		t.Errorf("45-minute halves: %s", got)
	}
}

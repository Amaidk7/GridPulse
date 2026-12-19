package reservation

import (
	"sort"
	"time"
)

// Policy constants (README mein likho)
const (
	MinDuration     = time.Minute
	MaxDuration     = 4 * time.Hour
	MaxAdvance      = 30 * 24 * time.Hour
	EarlyStartGrace = 10 * time.Minute // reserved driver start_at se itna pehle shuru kar sakta hai
)

// Window ek half-open time range hai: [Start, End)
type Window struct{ Start, End time.Time }

type ValidationError struct{ Code, Detail string }

// ValidateWindow booking ki time-limits check karta hai (database se pehle ki pehli deewar).
func ValidateWindow(now, start, end time.Time) *ValidationError {
	switch {
	case !end.After(start):
		return &ValidationError{"end_before_start", "end_at must be after start_at"}
	case !start.After(now):
		return &ValidationError{"start_in_past", "start_at must be in the future"}
	case end.Sub(start) < MinDuration:
		return &ValidationError{"too_short", "a reservation must be at least 1 minute long"}
	case end.Sub(start) > MaxDuration:
		return &ValidationError{"too_long", "a reservation can be at most 4 hours long"}
	case start.Sub(now) > MaxAdvance:
		return &ValidationError{"too_far_ahead", "reservations can be made at most 30 days ahead"}
	}
	return nil
}

// FreeWindows [from, to) ke andar wo hisse nikalta hai jo busy windows se khali hain.
// busy windows overlap kar sakti hain ya range ke bahar ja sakti hain.
func FreeWindows(from, to time.Time, busy []Window) []Window {
	if !to.After(from) {
		return nil
	}
	sorted := make([]Window, len(busy))
	copy(sorted, busy)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start.Before(sorted[j].Start) })

	var free []Window
	cursor := from
	for _, b := range sorted {
		if !b.End.After(cursor) {
			continue // poori tarah cursor se pehle
		}
		if !b.Start.Before(to) {
			break // range ke end ya uske baad shuru hoti hai
		}
		if b.Start.After(cursor) {
			free = append(free, Window{cursor, b.Start})
		}
		cursor = b.End
		if !cursor.Before(to) {
			break
		}
	}
	if cursor.Before(to) {
		free = append(free, Window{cursor, to})
	}
	return free
}

package stats

import (
	"testing"
	"time"
)

func TestValidatePeriodRange(t *testing.T) {
	now := time.Date(2026, 4, 20, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		from, to string
		want     PeriodRangeIssue
	}{
		{name: "valid closed range", from: "2026-04-01", to: "2026-04-15", want: PeriodRangeValid},
		{name: "valid open range", from: "2026-04-01", want: PeriodRangeValid},
		{name: "single day", from: "2026-04-15", to: "2026-04-15", want: PeriodRangeValid},
		{name: "today", from: "2026-04-20", to: "2026-04-20", want: PeriodRangeValid},
		{name: "missing from", to: "2026-04-15", want: PeriodRangeFromMissing},
		{name: "malformed from", from: "2026-13-40", want: PeriodRangeFromInvalid},
		{name: "wrong from layout", from: "04/01/2026", want: PeriodRangeFromInvalid},
		{name: "future from", from: "2999-01-01", want: PeriodRangeFromFuture},
		{name: "malformed to", from: "2026-04-01", to: "soon", want: PeriodRangeToInvalid},
		{name: "future to", from: "2026-04-01", to: "2999-01-01", want: PeriodRangeToFuture},
		{name: "inverted", from: "2026-04-15", to: "2026-04-01", want: PeriodRangeInverted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pq, got := ValidatePeriodRange(tt.from, tt.to, now)
			if got != tt.want {
				t.Fatalf("ValidatePeriodRange(%q, %q) issue = %d, want %d", tt.from, tt.to, got, tt.want)
			}
			if tt.want != PeriodRangeValid {
				if pq != (PeriodQuery{}) {
					t.Errorf("rejected range returned a non-zero query: %+v", pq)
				}
				return
			}
			if pq.From != tt.from || pq.To != tt.to || pq.Period != "" {
				t.Errorf("query = %+v, want From=%q To=%q and no preset", pq, tt.from, tt.to)
			}
		})
	}
}

// A user east of UTC is already on tomorrow's date while UTC is still on
// today. Their local "today" must be accepted; only a date that has not begun
// anywhere on Earth is in the future.
func TestIsFutureCalendarDateAllowsTheLocalDayAheadOfUTC(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 4, d, 0, 0, 0, 0, time.UTC) }

	lateUTC := time.Date(2026, 4, 20, 11, 0, 0, 0, time.UTC) // 01:00 on the 21st at UTC+14
	if IsFutureCalendarDate(day(20), lateUTC) {
		t.Error("the current UTC date was treated as future")
	}
	if IsFutureCalendarDate(day(21), lateUTC) {
		t.Error("the next UTC date was rejected although it has begun at UTC+14")
	}
	if !IsFutureCalendarDate(day(22), lateUTC) {
		t.Error("a date two days ahead was accepted; no timezone is that far ahead")
	}

	earlyUTC := time.Date(2026, 4, 20, 9, 0, 0, 0, time.UTC) // 23:00 on the 20th at UTC+14
	if !IsFutureCalendarDate(day(21), earlyUTC) {
		t.Error("the next UTC date was accepted before it began anywhere")
	}

	// now is normalised to UTC, so a zoned clock reads the same instant.
	zoned := lateUTC.In(time.FixedZone("west", -8*3600))
	if IsFutureCalendarDate(day(21), zoned) != IsFutureCalendarDate(day(21), lateUTC) {
		t.Error("the result depended on the location of now")
	}
}

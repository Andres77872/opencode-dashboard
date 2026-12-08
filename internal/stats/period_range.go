package stats

import "time"

// periodRangeDateLayout is the only accepted shape for explicit from/to dates.
const periodRangeDateLayout = "2006-01-02"

// PeriodRangeIssue names the rule an explicit from/to range broke. Every
// front end (HTTP API, TUI) words its own message, so the rule lives here and
// the wording stays with the caller.
type PeriodRangeIssue int

const (
	// PeriodRangeValid means the range is usable as-is.
	PeriodRangeValid PeriodRangeIssue = iota
	// PeriodRangeFromMissing means from was empty; a range needs a start date.
	PeriodRangeFromMissing
	// PeriodRangeFromInvalid means from is not a YYYY-MM-DD calendar date.
	PeriodRangeFromInvalid
	// PeriodRangeFromFuture means from has not started anywhere on Earth yet.
	PeriodRangeFromFuture
	// PeriodRangeToInvalid means to is set but not a YYYY-MM-DD calendar date.
	PeriodRangeToInvalid
	// PeriodRangeToFuture means to has not started anywhere on Earth yet.
	PeriodRangeToFuture
	// PeriodRangeInverted means from falls after to.
	PeriodRangeInverted
)

// ValidatePeriodRange applies the explicit date-range rule shared by every
// entry point that accepts a custom period: from is required and must be a
// YYYY-MM-DD date that is not in the future; to is optional (empty = now) and,
// when present, must be a non-future YYYY-MM-DD date on or after from.
//
// It returns the PeriodQuery for a valid range, or the zero query and the
// first rule the input broke.
func ValidatePeriodRange(from, to string, now time.Time) (PeriodQuery, PeriodRangeIssue) {
	if from == "" {
		return PeriodQuery{}, PeriodRangeFromMissing
	}
	fromTime, err := time.Parse(periodRangeDateLayout, from)
	if err != nil {
		return PeriodQuery{}, PeriodRangeFromInvalid
	}
	if IsFutureCalendarDate(fromTime, now) {
		return PeriodQuery{}, PeriodRangeFromFuture
	}
	if to != "" {
		toTime, err := time.Parse(periodRangeDateLayout, to)
		if err != nil {
			return PeriodQuery{}, PeriodRangeToInvalid
		}
		if IsFutureCalendarDate(toTime, now) {
			return PeriodQuery{}, PeriodRangeToFuture
		}
		if fromTime.After(toTime) {
			return PeriodQuery{}, PeriodRangeInverted
		}
	}
	return PeriodQuery{From: from, To: to}, PeriodRangeValid
}

// IsFutureCalendarDate reports whether a YYYY-MM-DD date (parsed as midnight
// UTC) has not started anywhere on Earth yet at now. The date comes from the
// user's local calendar, so "today" for someone east of UTC can be a day ahead
// of the UTC date; comparing against plain UTC would reject it as "in the
// future". UTC+14 is the furthest-ahead offset in use.
func IsFutureCalendarDate(date, now time.Time) bool {
	return date.After(now.UTC().Add(14 * time.Hour))
}

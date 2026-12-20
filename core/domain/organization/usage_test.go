package organization

import (
	"errors"
	"testing"
	"time"
)

func month(year int, m time.Month) time.Time {
	return time.Date(year, m, 1, 0, 0, 0, 0, time.UTC)
}

func TestAMonthRangeDefaultsToTheCurrentMonthAndSpansUpToTwelveMonths(t *testing.T) {
	now := time.Date(2026, time.December, 31, 23, 30, 0, 0, time.FixedZone("UTC-2", -2*3600))
	tests := []struct {
		name        string
		from, to    string
		first, last time.Time
	}{
		{"neither set is the current UTC month", "", "", month(2027, time.January), month(2027, time.January)},
		{"only to set is that month alone", "", "2026-03", month(2026, time.March), month(2026, time.March)},
		{"only from set ends at the current month", "2026-10", "", month(2026, time.October), month(2027, time.January)},
		{"across a year boundary", "2026-11", "2027-02", month(2026, time.November), month(2027, time.February)},
		{"twelve months", "2026-01", "2026-12", month(2026, time.January), month(2026, time.December)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, last, err := ParseMonthRange(tt.from, tt.to, now)

			if err != nil || !first.Equal(tt.first) || !last.Equal(tt.last) {
				t.Fatalf("range = %v to %v (%v), want %v to %v", first, last, err, tt.first, tt.last)
			}
		})
	}
}

func TestAMonthRangeBackwardsOverTwelveMonthsOrMalformedIsRefused(t *testing.T) {
	tests := []struct {
		name     string
		from, to string
	}{
		{"from after to", "2026-03", "2026-02"},
		{"thirteen months", "2026-01", "2027-01"},
		{"malformed from", "2026-1", "2026-02"},
		{"malformed to", "2026-01", "2026-13"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ParseMonthRange(tt.from, tt.to, time.Now())

			if !errors.Is(err, ErrInvalidMonth) {
				t.Fatalf("error = %v, want one wrapping ErrInvalidMonth", err)
			}
		})
	}
}

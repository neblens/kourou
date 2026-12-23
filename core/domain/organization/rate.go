package organization

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

var RateFamilies = []string{"read", "write", "transfer", "link", "chunk"}

var periodUnits = []struct {
	suffix  string
	seconds int
}{{"h", 3600}, {"m", 60}, {"s", 1}}

type Rate struct {
	Requests      int
	PeriodSeconds int
}

func parseRate(s string) (Rate, error) {
	count, window, _ := strings.Cut(s, "/")
	n, err := parseCount(count)
	period, ok := parsePeriod(window)
	rate := Rate{n, period}
	if err != nil || n == 0 || !ok || rate.Interval() == 0 {
		return Rate{}, fmt.Errorf("invalid rate %q: want <count>/[<n>]<s|m|h>", s)
	}
	return rate, nil
}

func (r Rate) Interval() time.Duration {
	return time.Duration(r.PeriodSeconds) * time.Second / time.Duration(r.Requests)
}

func ParseRateOrOff(s string) (*Rate, error) {
	if s == "off" {
		return nil, nil
	}
	rate, err := parseRate(s)
	if err != nil {
		return nil, fmt.Errorf("%w, or off", err)
	}
	return &rate, nil
}

func parseCount(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 31)
	return int(n), err
}

func parsePeriod(s string) (int, bool) {
	for _, unit := range periodUnits {
		digits, found := strings.CutSuffix(s, unit.suffix)
		if !found {
			continue
		}
		n, err := 1, error(nil)
		if digits != "" {
			n, err = parseCount(digits)
		}
		return n * unit.seconds, err == nil && n > 0 && n <= math.MaxInt32/unit.seconds
	}
	return 0, false
}

func (r Rate) String() string {
	unit := periodUnits[len(periodUnits)-1]
	for _, u := range periodUnits {
		if r.PeriodSeconds%u.seconds == 0 {
			unit = u
			break
		}
	}
	if n := r.PeriodSeconds / unit.seconds; n != 1 {
		return fmt.Sprintf("%d/%d%s", r.Requests, n, unit.suffix)
	}
	return fmt.Sprintf("%d/%s", r.Requests, unit.suffix)
}

func (r Rate) MarshalText() ([]byte, error) {
	return []byte(r.String()), nil
}

func (r *Rate) UnmarshalText(text []byte) error {
	parsed, err := parseRate(string(text))
	if err != nil {
		return err
	}
	*r = parsed
	return nil
}

package organization

import "testing"

func TestRateIsWrittenInTheLargestUnitDividingItsPeriod(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"per minute", "100/m", "100/m"},
		{"over several hours", "5/2h", "5/2h"},
		{"seconds that make no whole minute", "7/90s", "7/90s"},
		{"one second spelled with its count", "1/1s", "1/s"},
		{"seconds making whole minutes", "2/120s", "2/2m"},
		{"minutes making a whole hour", "3/60m", "3/h"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var rate Rate
			if err := rate.UnmarshalText([]byte(tt.in)); err != nil {
				t.Fatalf("UnmarshalText(%q) = %v, want no error", tt.in, err)
			}

			got, err := rate.MarshalText()

			if err != nil || string(got) != tt.want {
				t.Fatalf("MarshalText = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestMalformedRatesAreRefused(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"zero count", "0/m"},
		{"per day", "5/d"},
		{"without a period", "5"},
		{"a signed count", "+100/m"},
		{"a signed period", "5/+2h"},
		{"over zero minutes", "5/0m"},
		{"a period overflowing", "1/9223372036854775807h"},
		{"more than one request a nanosecond", "2000000000/s"},
		{"a count over 32 bits", "2147483648/h"},
		{"a period over 32 bits", "1/2147483648s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if rate, err := parseRate(tt.in); err == nil {
				t.Fatalf("parseRate(%q) = %+v, want an error", tt.in, rate)
			}
		})
	}
}

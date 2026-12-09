package cmdline

import "testing"

func TestSizesAreReadAsBytesOrWithADecimalOrBinaryUnit(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int64
	}{
		{"plain bytes", "1048576", 1 << 20},
		{"decimal unit", "10GB", 10_000_000_000},
		{"binary unit", "10GiB", 10 << 30},
		{"any case", "10gib", 10 << 30},
		{"decimal and space", "1.5 GiB", 3 << 29},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSize(tt.value)

			if err != nil || got != tt.want {
				t.Fatalf("ParseSize(%q) = %d, %v, want %d", tt.value, got, err, tt.want)
			}
		})
	}
}

func TestInvalidSizesAreRefused(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{"negative", "-1"},
		{"unknown unit", "10XB"},
		{"overflow", "9000000TiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := ParseSize(tt.value); err == nil {
				t.Fatalf("ParseSize(%q) = %d, want an error", tt.value, got)
			}
		})
	}
}

func TestSizesAreShownInBinaryUnitsWithAtMostOneDecimal(t *testing.T) {
	tests := []struct {
		name string
		size int64
		want string
	}{
		{"bytes", 900, "900 B"},
		{"whole unit", 512 << 20, "512 MiB"},
		{"one decimal", 3 << 29, "1.5 GiB"},
		{"rounds up to the next unit", 1<<20 - 1, "1 MiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatSize(tt.size); got != tt.want {
				t.Fatalf("FormatSize(%d) = %q, want %q", tt.size, got, tt.want)
			}
		})
	}
}

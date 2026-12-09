package cmdline

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/neblens/kourou/core/domain/organisation"
)

const sizeUnit = 1024

var (
	sizeMultipliers = map[string]int64{
		"": 1, "b": 1,
		"kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12,
		"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40,
	}
	binaryUnits = []string{"B", "KiB", "MiB", "GiB", "TiB"}
)

func ParseSize(value string) (int64, error) {
	s := strings.TrimSpace(value)
	end := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	if end == -1 {
		end = len(s)
	}
	multiplier, known := sizeMultipliers[strings.ToLower(strings.TrimSpace(s[end:]))]
	size, isNumber := new(big.Rat).SetString(s[:end])
	if end == 0 || !known || !isNumber {
		return 0, fmt.Errorf("invalid size %q: want bytes or a number with KB, MB, GB, TB, KiB, MiB, GiB or TiB", value)
	}
	size.Mul(size, new(big.Rat).SetInt64(multiplier))
	if !size.IsInt() || size.Num().Cmp(big.NewInt(math.MaxInt64)) > 0 {
		return 0, fmt.Errorf("invalid size %q: want a whole number of bytes up to %d", value, int64(math.MaxInt64))
	}
	return size.Num().Int64(), nil
}

func ParseLimit(value string) (int64, error) {
	if value == "unlimited" {
		return organisation.UnlimitedStorage, nil
	}
	limit, err := ParseSize(value)
	if err != nil {
		return 0, fmt.Errorf("%w, or unlimited", err)
	}
	return limit, nil
}

func FormatLimit(limit int64) string {
	if limit == organisation.UnlimitedStorage {
		return "unlimited"
	}
	return FormatSize(limit)
}

func FormatSize(size int64) string {
	value, unit := float64(size), 0
	for math.Round(value*10)/10 >= sizeUnit && unit < len(binaryUnits)-1 {
		value /= sizeUnit
		unit++
	}
	return strings.TrimSuffix(strconv.FormatFloat(value, 'f', 1, 64), ".0") + " " + binaryUnits[unit]
}

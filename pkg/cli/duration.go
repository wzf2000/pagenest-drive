package cli

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseDurationSeconds parses durations like "7d", "24h", "30m", "90s", "1d12h", or raw integer seconds.
func ParseDurationSeconds(raw string) (int, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || s == "0" || s == "never" {
		return 0, nil
	}
	if secs, err := strconv.Atoi(s); err == nil {
		if secs < 0 {
			return 0, fmt.Errorf("duration cannot be negative: %q", raw)
		}
		return secs, nil
	}

	total := 0
	i := 0
	for i < len(s) {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start || i >= len(s) {
			return 0, fmt.Errorf("invalid duration %q (expected e.g. 7d, 24h, 30m, 3600s)", raw)
		}
		val, err := strconv.Atoi(s[start:i])
		if err != nil || val < 0 {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		unit := s[i]
		i++
		switch unit {
		case 'd':
			total += val * 86400
		case 'h':
			total += val * 3600
		case 'm':
			total += val * 60
		case 's':
			total += val
		default:
			return 0, fmt.Errorf("unsupported duration unit %q in %q", string(unit), raw)
		}
	}
	if total <= 0 {
		return 0, fmt.Errorf("duration must be positive: %q", raw)
	}
	return total, nil
}

package config

import (
	"strconv"
	"strings"
	"time"
)

// ParseDuration is time.ParseDuration plus whole days, such as "7d", which
// suit settings like min_age.
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil {
			return time.Duration(n) * 24 * time.Hour, nil
		}
	}
	return time.ParseDuration(s)
}

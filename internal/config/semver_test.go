package config

import "testing"

func TestSemverOverride(t *testing.T) {
	for value, ok := range map[string]bool{"patch": true, "Minor": true, "": true, "newest": false} {
		cfg := Default()
		v := value
		cfg.Containers = map[string]Override{"db": {Semver: &v}}
		if err := cfg.Validate(); (err == nil) != ok {
			t.Errorf("semver %q: err = %v", value, err)
		}
	}
}

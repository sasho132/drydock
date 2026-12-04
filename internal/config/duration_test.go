package config

import (
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, " 1d ": 24 * time.Hour, "0d": 0, "36h": 36 * time.Hour} {
		if got, err := ParseDuration(in); err != nil || got != want {
			t.Errorf("ParseDuration(%q) = %s, %v", in, got, err)
		}
	}
	for _, in := range []string{"d", "1.5d", "1w", ""} {
		if _, err := ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q) succeeded", in)
		}
	}
}

func TestMinAgeSettings(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("min_age: 2d\ncontainers:\n  db:\n    min_age: 0\n  web: {}\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MinAge.Duration != 48*time.Hour || cfg.Containers["db"].MinAge == nil || cfg.Containers["web"].MinAge != nil {
		t.Errorf("cfg = %+v", cfg)
	}

	c := Default()
	if err := c.ApplyEnv(func(k string) (string, bool) {
		return map[string]string{"DRYDOCK_MIN_AGE": "3d"}[k], k == "DRYDOCK_MIN_AGE"
	}); err != nil {
		t.Fatal(err)
	}
	if c.MinAge.Duration != 72*time.Hour {
		t.Errorf("env = %s", c.MinAge.Duration)
	}

	c.MinAge.Duration = -time.Hour
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "min_age") {
		t.Errorf("negative = %v", err)
	}
	c = Default()
	c.Containers = map[string]Override{"db": {MinAge: &Duration{-time.Hour}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "containers.db.min_age") {
		t.Errorf("negative override = %v", err)
	}
}

func TestWindowSettings(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("window: Mon 02:00-03:00\ncontainers:\n  db:\n    window: \"\"\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Window != "Mon 02:00-03:00" || cfg.Containers["db"].Window == nil || *cfg.Containers["db"].Window != "" {
		t.Errorf("cfg = %+v", cfg)
	}
	c := Default()
	c.Window = "Mon 02:00"
	if err := c.Validate(); err == nil {
		t.Error("invalid window accepted")
	}
	c = Default()
	bad := "26:00-27:00"
	c.Containers = map[string]Override{"db": {Window: &bad}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "containers.db") {
		t.Errorf("invalid override = %v", err)
	}
}

func TestLastChangeFor(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("api:\n  ui:\n    last_change_for: 7d\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.API.UI.LastChangeFor.Duration != 7*24*time.Hour {
		t.Errorf("yaml = %s", cfg.API.UI.LastChangeFor.Duration)
	}
	c := Default()
	if err := c.ApplyEnv(func(k string) (string, bool) {
		return map[string]string{"DRYDOCK_UI_LAST_CHANGE_FOR": "36h"}[k], k == "DRYDOCK_UI_LAST_CHANGE_FOR"
	}); err != nil {
		t.Fatal(err)
	}
	if c.API.UI.LastChangeFor.Duration != 36*time.Hour {
		t.Errorf("env = %s", c.API.UI.LastChangeFor.Duration)
	}
	c.API.UI.LastChangeFor.Duration = -time.Hour
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "last_change_for") {
		t.Errorf("negative = %v", err)
	}
}

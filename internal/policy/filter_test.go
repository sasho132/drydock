package policy

import (
	"slices"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/model"
)

func named(name, id string) Policy {
	return Policy{Container: &model.Container{Inspect: container.InspectResponse{
		Name: "/" + name, ID: id, State: &container.State{Running: true},
	}}}
}

func TestFilter(t *testing.T) {
	const idA, idB = "aaaaaaaaaaaaaaaa1111", "bbbbbbbbbbbbbbbb2222"
	all := []Policy{named("app", idA), named("app-db", idB)}
	tests := []struct {
		only, want, unmatched []string
	}{
		{nil, []string{"app", "app-db"}, nil},
		{[]string{"app"}, []string{"app"}, nil},
		{[]string{" app-db ", "app"}, []string{"app", "app-db"}, nil},
		{[]string{"ap"}, nil, []string{"ap"}},
		{[]string{idB}, []string{"app-db"}, nil},
		{[]string{idB[:12]}, []string{"app-db"}, nil},
		{[]string{idB[:4]}, nil, []string{idB[:4]}},
		{[]string{""}, nil, nil},
	}
	for _, tt := range tests {
		kept, unmatched := Filter(all, tt.only)
		if got := Level(kept).Names(); !slices.Equal(got, tt.want) || !slices.Equal(unmatched, tt.unmatched) {
			t.Errorf("Filter(%q) = %v, %v; want %v, %v", tt.only, got, unmatched, tt.want, tt.unmatched)
		}
	}
}

func TestSelectSkipsBackups(t *testing.T) {
	cfg := config.Default()
	cfg.IncludeStopped = true
	c := named("web_drydock_backup_1796154179000000000", "x").Container
	c.Inspect.Config = &container.Config{Image: "app:latest"}
	kept, skipped := Select([]*model.Container{c}, cfg)
	if len(kept) != 0 || len(skipped) != 1 || skipped[0].Reason != ReasonBackup {
		t.Errorf("kept = %v, skipped = %v", kept, skipped)
	}
}

func TestMinAgePolicy(t *testing.T) {
	cfg := config.Default()
	cfg.MinAge.Duration = time.Hour
	c := named("web", "x").Container
	c.Inspect.Config = &container.Config{Labels: map[string]string{"drydock.min-age": "2d"}}
	if p, err := Resolve(c, cfg); err != nil || p.MinAge != 48*time.Hour {
		t.Errorf("label: %s, %v", p.MinAge, err)
	}
	cfg.Containers = map[string]config.Override{"web": {MinAge: &config.Duration{}}}
	if p, _ := Resolve(c, cfg); p.MinAge != 0 {
		t.Errorf("an override of 0 must switch it off: %s", p.MinAge)
	}
	c.Inspect.Config.Labels["drydock.min-age"] = "-1h"
	if _, err := Resolve(c, cfg); err == nil {
		t.Error("negative label accepted")
	}
}

func TestWindowPolicy(t *testing.T) {
	cfg := config.Default()
	cfg.Window = "Mon 02:00-03:00"
	c := named("web", "x").Container
	c.Inspect.Config = &container.Config{Labels: map[string]string{}}
	if p, _ := Resolve(c, cfg); p.Window.String() != "Mon 02:00-03:00" {
		t.Errorf("global = %q", p.Window)
	}
	c.Inspect.Config.Labels["drydock.window"] = "Sun 04:00-05:00"
	if p, _ := Resolve(c, cfg); p.Window.String() != "Sun 04:00-05:00" {
		t.Errorf("label = %q", p.Window)
	}
	anytime := ""
	cfg.Containers = map[string]config.Override{"web": {Window: &anytime}}
	if p, _ := Resolve(c, cfg); !p.Window.Always() {
		t.Errorf("an empty override must lift the window: %q", p.Window)
	}
	c.Inspect.Config.Labels["drydock.window"] = "whenever"
	if _, err := Resolve(c, cfg); err == nil {
		t.Error("invalid label accepted")
	}
}

func TestSemverOverride(t *testing.T) {
	cfg := config.Default()
	c := named("db", "x").Container
	c.Inspect.Config = &container.Config{Image: "postgres:16.4.1", Labels: map[string]string{"drydock.semver": "patch"}}
	if p, err := Resolve(c, cfg); err != nil || p.Semver != "patch" {
		t.Fatalf("label = %q, %v", p.Semver, err)
	}
	for value, want := range map[string]string{"major": "major", "": ""} {
		v := value
		cfg.Containers = map[string]config.Override{"db": {Semver: &v}}
		if p, err := Resolve(c, cfg); err != nil || string(p.Semver) != want {
			t.Errorf("override %q = %q, %v", value, p.Semver, err)
		}
	}
}

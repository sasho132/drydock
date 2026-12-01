package policy

import (
	"slices"
	"testing"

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

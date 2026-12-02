package scheduler

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/engine"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/notify"
	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

// updatingWorld always has an update available and records when containers
// are recreated.
type updatingWorld struct {
	fakeWorld
	mu        sync.Mutex
	recreated []time.Duration
}

func (w *updatingWorld) Resolve(context.Context, string, registry.Platform, ...string) (registry.Result, error) {
	return registry.Result{Digest: "sha256:new"}, nil
}

func (w *updatingWorld) Pull(context.Context, string, string) (string, error) {
	return "sha256:pulled", nil
}

func (w *updatingWorld) Inspect(_ context.Context, id string) (*model.Container, error) {
	return w.containers[0], nil
}

func (w *updatingWorld) Recreate(_ context.Context, c *model.Container, _ docker.RecreateOptions) (docker.RecreateResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.recreated = append(w.recreated, time.Since(w.start))
	return docker.RecreateResult{Snapshot: c.Snapshot()}, nil
}

func (w *updatingWorld) RemoveImage(context.Context, string) error { return nil }

// firstUpdate returns when the first update was applied, as an offset from the
// start, with a 6h check interval and the given policy.
func firstUpdate(t *testing.T, minAge time.Duration, window func(start time.Time) string) time.Duration {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	var first time.Duration = -1
	synctest.Test(t, func(t *testing.T) {
		w := &updatingWorld{fakeWorld: fakeWorld{start: time.Now(), checks: map[string][]time.Duration{}}}
		w.add("web", "")
		cfg := config.Default()
		cfg.Interval = config.Duration{Duration: 6 * time.Hour}
		cfg.MinAge = config.Duration{Duration: minAge}
		cfg.Window = window(w.start)
		store, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		s := New(engine.New(cfg, w, w, store, notify.New(nil, log), nil, log), cfg, log)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Hour)
		defer cancel()
		if err := s.Run(ctx); err != nil {
			t.Error(err)
		}
		if len(w.recreated) > 0 {
			first = w.recreated[0]
		}
	})
	return first
}

func clock(start time.Time, from, to time.Duration) string {
	return start.Add(from).Format("15:04") + "-" + start.Add(to).Format("15:04")
}

func TestUpdatesApplyWhenTheyMay(t *testing.T) {
	const h, m = time.Hour, time.Minute
	tests := map[string]struct {
		minAge time.Duration
		window func(time.Time) string
		want   time.Duration
	}{
		"no restriction": {0, func(time.Time) string { return "" }, 0},
		// Both fall between the 6h checks: the scheduler wakes up for them.
		"minimum age":               {90 * m, func(time.Time) string { return "" }, 90 * m},
		"window opens":              {0, func(s time.Time) string { return clock(s, h, 2*h) }, h},
		"age, then the next window": {2 * h, func(s time.Time) string { return clock(s, h, 90*m) }, 25 * h},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := firstUpdate(t, tt.minAge, tt.window); got != tt.want {
				t.Errorf("first update after %s, want %s", got, tt.want)
			}
		})
	}
}

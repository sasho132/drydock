package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/engine"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/notify"
	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

// fakeWorld is a Docker daemon and registry in which nothing ever changes. It
// records when each image is checked, as an offset from the start.
type fakeWorld struct {
	engine.Docker // anything not overridden panics

	mu         sync.Mutex
	start      time.Time
	containers []*model.Container
	listErr    error
	checks     map[string][]time.Duration
}

func (f *fakeWorld) List(context.Context) ([]*model.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.containers), f.listErr
}

func (f *fakeWorld) Resolve(_ context.Context, ref string, _ registry.Platform, _ ...string) (registry.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks[ref] = append(f.checks[ref], time.Since(f.start))
	return registry.Result{}, errors.New("not interested")
}

func (f *fakeWorld) DockerAuth(string) string { return "" }

func (f *fakeWorld) Tags(context.Context, string) ([]string, error) { return nil, nil }

func (f *fakeWorld) add(name, schedule string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	labels := map[string]string{}
	if schedule != "" {
		labels["drydock.schedule"] = schedule
	}
	f.containers = append(f.containers, &model.Container{Inspect: container.InspectResponse{
		ID: name + "-id", Name: "/" + name, Image: "sha256:" + name,
		Config: &container.Config{Image: name, Labels: labels}, HostConfig: &container.HostConfig{},
		State: &container.State{Running: true, Status: container.StateRunning},
	}})
}

// simulate runs a scheduler on a fake clock. setup may start goroutines that
// change the world later.
func simulate(t *testing.T, d time.Duration, setup func(*fakeWorld, *Scheduler)) map[string][]time.Duration {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	var checks map[string][]time.Duration
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWorld{start: time.Now(), checks: map[string][]time.Duration{}}
		cfg := config.Default()
		cfg.Interval = config.Duration{Duration: time.Hour}
		store, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		s := New(engine.New(cfg, w, w, store, notify.New(nil, log), nil, log), cfg, log)
		setup(w, s)
		ctx, cancel := context.WithTimeout(t.Context(), d)
		defer cancel()
		if err := s.Run(ctx); err != nil {
			t.Error(err)
		}
		if got := time.Since(w.start); got != d {
			t.Errorf("Run returned after %s, want %s", got, d)
		}
		checks = w.checks
	})
	return checks
}

func expect(t *testing.T, checks map[string][]time.Duration, name string, want ...time.Duration) {
	t.Helper()
	if got := checks[name]; !slices.Equal(got, want) {
		t.Errorf("%s checked at %v, want %v", name, got, want)
	}
}

func TestRunFollowsGlobalAndPerContainerSchedules(t *testing.T) {
	got := simulate(t, 150*time.Minute, func(w *fakeWorld, _ *Scheduler) {
		w.add("hourly", "")
		w.add("fast", "45m")
		w.add("broken", "every now and then") // falls back to the interval
	})
	const m = time.Minute
	expect(t, got, "hourly", 0, 60*m, 120*m)
	expect(t, got, "fast", 0, 45*m, 90*m, 135*m)
	expect(t, got, "broken", 0, 60*m, 120*m)
}

func TestRunWithoutInitialRun(t *testing.T) {
	got := simulate(t, 90*time.Minute, func(w *fakeWorld, s *Scheduler) {
		w.add("web", "")
		s.Immediate = false
	})
	expect(t, got, "web", time.Hour)
}

func TestRunDiscoversNewContainers(t *testing.T) {
	got := simulate(t, 30*time.Minute, func(w *fakeWorld, _ *Scheduler) {
		w.add("old", "")
		go func() {
			time.Sleep(10*time.Minute + 30*time.Second)
			w.add("new", "")
		}()
	})
	expect(t, got, "new", 11*time.Minute) // within one refresh
}

func TestRunOnlySelected(t *testing.T) {
	got := simulate(t, time.Minute, func(w *fakeWorld, s *Scheduler) {
		w.add("app", "")
		w.add("app-db", "")
		s.Only = []string{"app"}
	})
	expect(t, got, "app", 0)
	expect(t, got, "app-db")
}

func TestRunSurvivesDaemonOutage(t *testing.T) {
	got := simulate(t, 10*time.Minute, func(w *fakeWorld, _ *Scheduler) {
		w.add("web", "")
		w.listErr = errors.New("daemon down")
		go func() {
			time.Sleep(75 * time.Second)
			w.mu.Lock()
			defer w.mu.Unlock()
			w.listErr = nil
		}()
	})
	expect(t, got, "web", 90*time.Second) // retries every 30s
}

func TestScheduledForceDoesNotRetryHolds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		store, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.AddHold("web", state.Hold{ImageID: "sha256:bad", Reason: state.HoldFailed}); err != nil {
			t.Fatal(err)
		}
		w := &heldWorld{fakeWorld{start: time.Now(), checks: map[string][]time.Duration{}}}
		w.add("web", "")
		w.containers[0].Inspect.Config.Labels["drydock.no-pull"] = "true"
		cfg := config.Default()
		log := slog.New(slog.NewTextHandler(io.Discard, nil))
		s := New(engine.New(cfg, w, w, store, notify.New(nil, log), nil, log), cfg, log)
		s.Force = true
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if err := s.Run(ctx); err != nil {
			t.Fatal(err)
		}
		// Recreate is not implemented by the fake, so trying it would panic.
		if p := store.Pending(); len(p) != 1 || p[0].Reason != state.PendingReasonHeld {
			t.Errorf("pending = %+v", p)
		}
	})
}

type heldWorld struct{ fakeWorld }

func (*heldWorld) ImageID(context.Context, string) (string, error) { return "sha256:bad", nil }

package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"encoding/json"

	"github.com/moby/moby/api/types/container"
	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/notify"
	"github.com/sasho132/drydock/internal/state"
)

func exited(c *model.Container, at time.Time) {
	c.Inspect.State = &container.State{Status: container.StateExited, FinishedAt: at.Format(time.RFC3339Nano)}
}

func TestRecoverStartsOnlyWhatItStopped(t *testing.T) {
	const timeout = 30 * time.Second
	begun := time.Now().Add(-time.Hour)
	tests := map[string]struct {
		prepare func(h *harness, c *model.Container)
		started bool
		kept    bool // the record survives
	}{
		"stopped by the update":    {func(_ *harness, c *model.Container) { exited(c, begun.Add(5*time.Second)) }, true, false},
		"killed at the timeout":    {func(_ *harness, c *model.Container) { exited(c, begun.Add(timeout+time.Second)) }, true, false},
		"stopped later by someone": {func(_ *harness, c *model.Container) { exited(c, begun.Add(10*time.Minute)) }, false, false},
		"stopped long before":      {func(_ *harness, c *model.Container) { exited(c, begun.Add(-time.Minute)) }, false, false},
		"no exit time":             {func(_ *harness, c *model.Container) { exited(c, begun); c.Inspect.State.FinishedAt = "" }, false, false},
		"never started": {func(_ *harness, c *model.Container) {
			exited(c, begun)
			c.Inspect.State.Status = container.StateCreated
		}, false, false},
		"still running": {func(*harness, *model.Container) {}, false, false},
		"replaced":      {func(_ *harness, c *model.Container) { exited(c, begun); c.Inspect.ID = "another" }, false, false},
		"renamed":       {func(_ *harness, c *model.Container) { exited(c, begun); c.Inspect.Name = "/else" }, false, false},
		"monitor-only": {func(_ *harness, c *model.Container) {
			exited(c, begun)
			c.Inspect.Config.Labels = map[string]string{"drydock.monitor-only": "true"}
		}, true, false},
		"start fails": {func(h *harness, c *model.Container) {
			exited(c, begun)
			h.docker.startErr = errors.New("port in use")
		}, true, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := testContainer("web", "app:latest", "sha256:old", "sha256:aaa", nil)
			h := newHarness(t, c)
			if err := h.store.BeginStop("web", state.Stop{ContainerID: c.ID(), At: begun, Timeout: timeout}); err != nil {
				t.Fatal(err)
			}
			tt.prepare(h, c)
			if err := h.engine.Recover(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			if (len(h.docker.started) == 1) != tt.started {
				t.Errorf("started = %v, want %v", h.docker.started, tt.started)
			}
			if (len(h.store.Stops()) == 1) != tt.kept {
				t.Errorf("records = %v, want kept = %v", h.store.Stops(), tt.kept)
			}
			if hist := h.store.History(0); (len(hist) == 1) != tt.started {
				t.Errorf("history = %+v", hist)
			}
		})
	}
}

func TestRecoverWaitsForAStopInProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		store, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		c := testContainer("web", "app:latest", "sha256:old", "sha256:aaa", nil)
		d := &stoppingDocker{fakeDocker: fakeDocker{containers: []*model.Container{c}}, at: time.Now().Add(20 * time.Second)}
		eng := New(config.Default(), d, &fakeResolver{}, store, nil, nil, nil)
		if err := store.BeginStop("web", state.Stop{ContainerID: c.ID(), At: time.Now(), Timeout: 30 * time.Second}); err != nil {
			t.Fatal(err)
		}
		// Interrupted while waiting: nothing is lost.
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := eng.Recover(ctx, nil); err != nil || len(store.Stops()) != 1 {
			t.Fatalf("err = %v, records = %v", err, store.Stops())
		}
		if err := eng.Recover(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(d.started, []string{c.ID()}) || len(store.Stops()) != 0 {
			t.Errorf("started = %v, records = %v", d.started, store.Stops())
		}
	})
}

// stoppingDocker reports its container as running until at.
type stoppingDocker struct {
	fakeDocker
	at time.Time
}

func (d *stoppingDocker) Inspect(ctx context.Context, id string) (*model.Container, error) {
	if c := d.containers[0]; c.Running() && !time.Now().Before(d.at) {
		exited(c, d.at)
	}
	return d.fakeDocker.Inspect(ctx, id)
}

func TestRecoverGivesUpOnAStopThatNeverHappened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	synctest.Test(t, func(t *testing.T) {
		store, err := state.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		c := testContainer("web", "app:latest", "sha256:old", "sha256:aaa", nil)
		d := &fakeDocker{containers: []*model.Container{c}}
		if err := store.BeginStop("web", state.Stop{ContainerID: c.ID(), At: time.Now(), Timeout: 30 * time.Second}); err != nil {
			t.Fatal(err)
		}
		begin := time.Now()
		if err := New(config.Default(), d, &fakeResolver{}, store, nil, nil, nil).Recover(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(begin); took != 40*time.Second || len(d.started) != 0 || len(store.Stops()) != 0 {
			t.Errorf("took %s, started = %v, records = %v", took, d.started, store.Stops())
		}
	})
}

func TestRecoverOnlyKeepsOtherRecords(t *testing.T) {
	c := testContainer("web", "app:latest", "sha256:old", "sha256:aaa", nil)
	h := newHarness(t, c)
	begun := time.Now().Add(-time.Hour)
	exited(c, begun)
	if err := h.store.BeginStop("web", state.Stop{ContainerID: c.ID(), At: begun, Timeout: time.Second}); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.Recover(context.Background(), []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if len(h.docker.started) != 0 || len(h.store.Stops()) != 1 {
		t.Errorf("started = %v, records = %v", h.docker.started, h.store.Stops())
	}
}

func TestRecoverParkedByThisInstanceIgnoresPolicy(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		c := testContainer("web"+stamp, "app:latest", "sha256:old", "sha256:aaa", map[string]string{"drydock.monitor-only": "true"})
		h := newHarness(t, c)
		h.docker.recoverAction = docker.RecoverRestored
		if recorded {
			if err := h.store.BeginStop("web", state.Stop{ContainerID: c.ID(), At: time.Now(), Timeout: time.Second}); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.engine.Recover(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		if (len(h.docker.recovered) == 1) != recorded || len(h.store.Stops()) != 0 {
			t.Errorf("recorded = %v: recovered = %v, records = %v", recorded, h.docker.recovered, h.store.Stops())
		}
	}
}

func TestRecoverKeepsRecordOfUnrecoveredBackup(t *testing.T) {
	c := testContainer("web"+stamp, "app:latest", "sha256:old", "sha256:aaa", nil)
	h := newHarness(t, c)
	h.docker.recoverAction, h.docker.recoverErr = docker.RecoverSkipped, errors.New("boom")
	if err := h.store.BeginStop("web", state.Stop{ContainerID: c.ID(), At: time.Now(), Timeout: time.Second}); err != nil {
		t.Fatal(err)
	}
	if err := h.engine.Recover(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(h.store.Stops()) != 1 {
		t.Error("record lost")
	}
}

func TestStopIsRecordedOnlyWhileUpdating(t *testing.T) {
	tests := map[string]struct {
		err         error
		leavesDown  bool
		wantRecords int
	}{
		"success":                   {nil, false, 0},
		"failure, still running":    {errors.New("unhealthy"), false, 0},
		"failure, container is off": {errors.New("restart failed"), true, 1},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			h := webHarness(t, nil)
			h.docker.recreateFn = func(c *model.Container, opts docker.RecreateOptions) (docker.RecreateResult, error) {
				stop, ok := h.store.Stops()["web"]
				if !ok || stop.ContainerID != c.ID() || stop.Timeout != opts.StopTimeout || time.Since(stop.At) > time.Minute {
					t.Errorf("record during update = %+v", h.store.Stops())
				}
				if tt.leavesDown {
					exited(h.docker.containers[0], time.Now())
				}
				return docker.RecreateResult{Snapshot: c.Snapshot()}, tt.err
			}
			h.run(t, Options{})
			if got := len(h.store.Stops()); got != tt.wantRecords {
				t.Errorf("records afterwards = %d, want %d", got, tt.wantRecords)
			}
		})
	}
}

func TestUpdateDoesNotStartUnrecorded(t *testing.T) {
	h := webHarness(t, nil)
	if err := h.store.Append(state.Entry{Container: "web", Status: state.StatusUpdated, Snapshot: &model.Snapshot{ImageID: "sha256:older"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.cfg.StateFile, []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := h.run(t, Options{})["web"].Status; got != state.StatusFailed {
		t.Errorf("status = %s", got)
	}
	if _, err := h.engine.Rollback(context.Background(), "web"); err == nil {
		t.Error("rollback succeeded")
	}
	if h.docker.recreateCalls+h.docker.rollbackCall != 0 {
		t.Error("container was touched without a record")
	}
}

func TestManualRollbackNotifies(t *testing.T) {
	var got []notify.Report
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var rep notify.Report
		if err := json.NewDecoder(r.Body).Decode(&rep); err != nil {
			t.Error(err)
		}
		got = append(got, rep)
	}))
	defer srv.Close()
	h := newHarness(t, testContainer("web", "app:latest", "sha256:new", "sha256:bbb", nil))
	h.engine.notify = notify.New([]config.Notification{{Type: "json", URL: srv.URL}}, nil)

	if _, err := h.engine.Rollback(context.Background(), "web"); err == nil || len(got) != 0 {
		t.Fatalf("no rollback point: err = %v, notifications = %d", err, len(got))
	}
	if err := h.store.Append(state.Entry{Container: "web", Status: state.StatusUpdated, Snapshot: &model.Snapshot{ImageID: "sha256:old"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.engine.Rollback(context.Background(), "web"); err != nil {
		t.Fatal(err)
	}
	h.docker.rollbackFn = func(*model.Container, model.Snapshot) (string, error) { return "", errors.New("unhealthy") }
	if _, err := h.engine.Rollback(context.Background(), "web"); err == nil {
		t.Fatal("expected an error")
	}
	if len(got) != 2 || !got[0].Manual || got[0].RolledBack != 1 || got[0].Failed != 0 ||
		!got[1].Manual || got[1].Failed != 1 || got[1].Results[0].Message != "unhealthy" {
		t.Errorf("notifications = %+v", got)
	}
}

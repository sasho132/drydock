package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

func (h *harness) run(t *testing.T, opts Options) map[string]Outcome {
	t.Helper()
	report, err := h.engine.Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Outcome{}
	for _, o := range report.Outcomes {
		out[o.Container] = o
	}
	return out
}

// failing makes updates of the named container roll back with err.
func (h *harness) failing(name string, err error) {
	h.docker.recreateFn = func(c *model.Container, _ docker.RecreateOptions) (docker.RecreateResult, error) {
		res := docker.RecreateResult{Snapshot: c.Snapshot()}
		if c.Name() != name {
			return res, nil
		}
		res.RolledBack = true
		return res, err
	}
}

func webHarness(t *testing.T, labels map[string]string) *harness {
	h := newHarness(t, testContainer("web", "app:latest", "sha256:old", "sha256:aaa", labels))
	h.resolver.result = registry.Result{Digest: "sha256:bbb"}
	h.docker.pullID = "sha256:new"
	return h
}

func TestFailedImageIsNotRetried(t *testing.T) {
	h := webHarness(t, nil)
	h.failing("web", errors.New("unhealthy"))
	if got := h.run(t, Options{})["web"].Status; got != state.StatusRolledBack {
		t.Fatalf("first run = %s", got)
	}
	if p := h.store.Pending(); len(p) != 1 || p[0].Reason != state.PendingReasonHeld {
		t.Errorf("pending = %+v", p)
	}
	for _, opts := range []Options{{}, {Force: true, Scheduled: true}, {CheckOnly: true}} {
		if got := h.run(t, opts)["web"].Status; got != state.StatusPending {
			t.Errorf("%+v = %s, want pending", opts, got)
		}
	}
	if h.docker.recreateCalls != 1 || h.docker.pullCalls != 1 {
		t.Errorf("recreates = %d, pulls = %d, want 1 each", h.docker.recreateCalls, h.docker.pullCalls)
	}

	// The same image under a new digest is recognised after the pull.
	h.resolver.result.Digest = "sha256:ccc"
	if got := h.run(t, Options{})["web"].Status; got != state.StatusPending || h.docker.recreateCalls != 1 {
		t.Errorf("same image, new digest = %s", got)
	}
	// A different image is applied.
	h.docker.recreateFn = nil
	h.resolver.result.Digest, h.docker.pullID = "sha256:ddd", "sha256:newer"
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("new image = %s", got)
	}
}

func TestForceRetriesAndReleasesHold(t *testing.T) {
	h := webHarness(t, nil)
	h.failing("web", errors.New("unhealthy"))
	h.run(t, Options{})
	h.docker.recreateFn = nil
	if got := h.run(t, Options{Force: true})["web"].Status; got != state.StatusUpdated {
		t.Fatalf("forced = %s", got)
	}
	if _, ok := h.store.Held("web", []string{"sha256:bbb"}, "sha256:new"); ok {
		t.Error("hold survived a successful update")
	}
}

func TestInconclusiveFailuresAreRetried(t *testing.T) {
	t.Run("tag moved", func(t *testing.T) {
		h := webHarness(t, nil)
		h.failing("web", fmt.Errorf("%w (rolled back)", docker.ErrImageChanged))
		h.run(t, Options{})
		h.run(t, Options{})
		if h.docker.recreateCalls != 2 {
			t.Errorf("recreates = %d, want 2", h.docker.recreateCalls)
		}
	})
	t.Run("interrupted", func(t *testing.T) {
		h := webHarness(t, nil)
		ctx, cancel := context.WithCancel(context.Background())
		h.docker.recreateFn = func(c *model.Container, _ docker.RecreateOptions) (docker.RecreateResult, error) {
			cancel()
			return docker.RecreateResult{RolledBack: true, Snapshot: c.Snapshot()}, context.Canceled
		}
		if _, err := h.engine.Run(ctx, Options{}); err != nil {
			t.Fatal(err)
		}
		if _, ok := h.store.Held("web", []string{"sha256:bbb"}, "sha256:new"); ok {
			t.Error("an interrupted update must not put the image on hold")
		}
	})
}

func TestManualRollbackSticks(t *testing.T) {
	current := testContainer("web", "app:latest", "sha256:new", "sha256:bbb", nil)
	h := newHarness(t, current)
	snap := &model.Snapshot{ContainerID: "x", Name: "web", ImageRef: "app:latest", ImageID: "sha256:old"}
	if err := h.store.Append(state.Entry{Container: "web", Status: state.StatusUpdated, Snapshot: snap}); err != nil {
		t.Fatal(err)
	}
	rollback := func() {
		t.Helper()
		if _, err := h.engine.Rollback(context.Background(), "web"); err != nil {
			t.Fatal(err)
		}
		h.docker.containers[0] = testContainer("web", "app:latest", "sha256:old", "sha256:aaa", nil)
	}
	rollback()
	rollback() // a second click must not disturb the hold
	if _, ok := h.store.Held("web", nil, "sha256:old"); ok {
		t.Error("the image that is running was put on hold")
	}

	h.resolver.result = registry.Result{Digest: "sha256:bbb"}
	h.docker.pullID = "sha256:new"
	if got := h.run(t, Options{})["web"].Status; got != state.StatusPending || h.docker.recreateCalls != 0 {
		t.Errorf("next cycle = %s, recreates = %d", got, h.docker.recreateCalls)
	}
}

func TestNoPullFollowsLocalTag(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.no-pull": "true"})
	h.resolver.err = errors.New("registry must not be contacted")

	h.docker.localIDErr = docker.ErrNotFound
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpToDate {
		t.Errorf("missing tag = %s", got)
	}
	h.docker.localIDErr = errors.New("daemon down")
	if got := h.run(t, Options{})["web"].Status; got != state.StatusFailed {
		t.Errorf("daemon error = %s", got)
	}
	h.docker.localID, h.docker.localIDErr = "sha256:old", nil
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpToDate || h.docker.recreateCalls != 0 {
		t.Errorf("same image = %s", got)
	}
	h.docker.localID = "sha256:built"
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("new local image = %s", got)
	}
	if h.docker.pullCalls != 0 || h.docker.lastRecreate.ImageID != "sha256:built" {
		t.Errorf("pulls = %d, recreated with %s", h.docker.pullCalls, h.docker.lastRecreate.ImageID)
	}

	// Holds apply to local images too.
	h.docker.localID = "sha256:bad"
	h.failing("web", errors.New("unhealthy"))
	h.run(t, Options{})
	calls := h.docker.recreateCalls
	if got := h.run(t, Options{})["web"].Status; got != state.StatusPending || h.docker.recreateCalls != calls {
		t.Errorf("bad local image = %s", got)
	}
}

func chainHarness(t *testing.T) *harness {
	dep := func(on string) map[string]string { return map[string]string{"drydock.depends-on": on} }
	h := newHarness(t,
		testContainer("db", "db:latest", "sha256:old", "sha256:aaa", nil),
		testContainer("api", "api:latest", "sha256:old", "sha256:aaa", dep("db")),
		testContainer("web", "web:latest", "sha256:old", "sha256:aaa", dep("api")),
		testContainer("other", "other:latest", "sha256:old", "sha256:aaa", nil))
	h.resolver.result = registry.Result{Digest: "sha256:bbb"}
	h.docker.pullID = "sha256:new"
	return h
}

func TestDependentsWaitForFailedDependency(t *testing.T) {
	h := chainHarness(t)
	h.failing("db", errors.New("unhealthy"))
	for cycle, dbWant := range []state.Status{state.StatusRolledBack, state.StatusPending} {
		got := h.run(t, Options{Scheduled: true})
		if got["db"].Status != dbWant || got["api"].Status != state.StatusPending || got["web"].Status != state.StatusPending {
			t.Errorf("cycle %d: %+v", cycle, got)
		}
		if got["other"].Status != state.StatusUpdated {
			t.Errorf("cycle %d: unrelated container = %s", cycle, got["other"].Status)
		}
	}
	// Asking for the dependent alone still works.
	if got := h.run(t, Options{Only: []string{"web"}})["web"].Status; got != state.StatusUpdated {
		t.Errorf("web alone = %s", got)
	}
}

func TestDependentsWaitForFailedPull(t *testing.T) {
	h := chainHarness(t)
	h.docker.pullErr = errors.New("no space left")
	got := h.run(t, Options{})
	if got["db"].Status != state.StatusFailed || got["api"].Status != state.StatusPending {
		t.Errorf("outcomes = %+v", got)
	}
}

func TestDependentsProceedWhenNothingFailedToApply(t *testing.T) {
	t.Run("dependency rolled back manually", func(t *testing.T) {
		h := chainHarness(t)
		h.engine.hold("db", state.Hold{Digests: []string{"sha256:bbb"}, Reason: state.HoldRolledBack})
		got := h.run(t, Options{})
		if got["db"].Status != state.StatusPending || got["api"].Status != state.StatusUpdated {
			t.Errorf("outcomes = %+v", got)
		}
	})
	t.Run("registry check fails", func(t *testing.T) {
		h := newHarness(t,
			testContainer("db", "db:latest", "sha256:old", "sha256:aaa", nil),
			testContainer("web", "web:latest", "sha256:old", "sha256:aaa",
				map[string]string{"drydock.depends-on": "db", "drydock.no-pull": "true"}))
		h.resolver.err = errors.New("unreachable")
		h.docker.localID = "sha256:built"
		got := h.run(t, Options{})
		if got["db"].Status != state.StatusFailed || got["web"].Status != state.StatusUpdated {
			t.Errorf("outcomes = %+v", got)
		}
	})
}

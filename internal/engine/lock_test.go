package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

func TestRunsWaitForOtherProcesses(t *testing.T) {
	h := webHarness(t, nil)
	other, err := state.Open(h.cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	release, err := other.Lock(context.Background(), nil)
	if errors.Is(err, state.ErrLockUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func(context.Context) error{
		"run":      func(ctx context.Context) error { _, err := h.engine.Run(ctx, Options{}); return err },
		"rollback": func(ctx context.Context) error { _, err := h.engine.Rollback(ctx, "web"); return err },
		"recover":  func(ctx context.Context) error { return h.engine.Recover(ctx, nil) },
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		if err := call(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s while locked = %v", name, err)
		}
		cancel()
	}
	if h.docker.pullCalls+h.docker.recreateCalls+h.docker.rollbackCall != 0 {
		t.Error("work was done without the lock")
	}
	release()
	// A failed wait must not leave the engine's own lock held.
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("after release = %s", got)
	}
}

func TestOngoingFailureIsRecordedOnce(t *testing.T) {
	h := webHarness(t, nil)
	for _, msg := range []string{"timeout from port 1", "timeout from port 2", "refused"} {
		h.resolver.err = errors.New(msg)
		if got := h.run(t, Options{})["web"].Status; got != state.StatusFailed {
			t.Fatalf("status = %s", got)
		}
	}
	if n := len(h.store.History(0)); n != 1 {
		t.Fatalf("registry failures recorded %d times, want once", n)
	}

	// A different kind of failure is news.
	h.resolver.err = nil
	h.resolver.result = registry.Result{Digest: "sha256:bbb"}
	h.docker.pullErr = errors.New("no space left")
	h.run(t, Options{})
	h.run(t, Options{})
	if n := len(h.store.History(0)); n != 2 {
		t.Fatalf("history = %d, want 2", n)
	}

	// So is one that is still going on much later.
	old := state.Entry{Time: time.Now().Add(-repeatWindow - time.Hour), Container: "web", Status: state.StatusFailed, Message: "pull: no space left"}
	if err := h.store.Append(old); err != nil {
		t.Fatal(err)
	}
	h.run(t, Options{})
	if n := len(h.store.History(0)); n != 4 {
		t.Errorf("history = %d, want 4", n)
	}
}

func TestFailedUpdatesAreAlwaysRecorded(t *testing.T) {
	h := webHarness(t, nil)
	h.failing("web", errors.New("verify new container: unhealthy"))
	for range 3 {
		h.run(t, Options{Force: true})
	}
	if n := len(h.store.History(0)); n != 3 {
		t.Errorf("history = %d, want every attempt", n)
	}
}

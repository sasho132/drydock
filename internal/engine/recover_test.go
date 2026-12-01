package engine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

const stamp = "_drydock_backup_1796154179000000000"

func TestApprovingOneContainerLeavesSimilarNamesAlone(t *testing.T) {
	h := newHarness(t,
		testContainer("app", "app:latest", "sha256:old", "sha256:aaa", nil),
		testContainer("app-db", "db:latest", "sha256:old", "sha256:aaa", map[string]string{"drydock.approve": "true"}))
	h.docker.pullID = "sha256:new"
	h.resolver.result = registry.Result{Digest: "sha256:bbb"}

	report, err := h.engine.Run(context.Background(), Options{Only: []string{"app"}, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Outcomes) != 1 || report.Outcomes[0].Container != "app" {
		t.Fatalf("outcomes = %+v", report.Outcomes)
	}
}

func TestRecoverRecordsOutcome(t *testing.T) {
	tests := []struct {
		action docker.RecoverAction
		err    error
		want   state.Status
	}{
		{docker.RecoverRestored, nil, state.StatusRolledBack},
		{docker.RecoverFinished, nil, state.StatusUpdated},
		{docker.RecoverSkipped, errors.New("boom"), state.StatusFailed},
	}
	for _, tt := range tests {
		h := newHarness(t, testContainer("web"+stamp, "app:latest", "sha256:old", "sha256:aaa", nil))
		h.docker.recoverAction, h.docker.recoverErr = tt.action, tt.err
		if err := h.engine.Recover(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		hist := h.store.History(0)
		if len(hist) != 1 || hist[0].Container != "web" || hist[0].Status != tt.want {
			t.Fatalf("%s: history = %+v", tt.action, hist)
		}
		// A finished update must still be a usable rollback point.
		if _, ok := h.store.LastSuccessful("web"); ok != (tt.want == state.StatusUpdated) {
			t.Errorf("%s: rollback point present = %v", tt.action, ok)
		}
	}
}

func TestRecoverLeavesOthersAlone(t *testing.T) {
	h := newHarness(t,
		testContainer("web"+stamp, "app:latest", "sha256:old", "sha256:aaa", nil),
		testContainer("web_drydock_backup_1796154170000000000", "app:latest", "sha256:older", "sha256:aaa", nil),
		testContainer("legacy_drydock_backup_1796154179", "app:latest", "sha256:old", "sha256:aaa", nil),
		testContainer("off"+stamp, "app:latest", "sha256:old", "sha256:aaa", map[string]string{"drydock.enable": "false"}),
		testContainer("mon"+stamp, "app:latest", "sha256:old", "sha256:aaa", map[string]string{"drydock.monitor-only": "true"}),
		testContainer("scoped"+stamp, "app:latest", "sha256:old", "sha256:aaa", map[string]string{"drydock.scope": "other"}),
		testContainer("plain", "app:latest", "sha256:old", "sha256:aaa", nil))
	h.docker.recoverAction = docker.RecoverRestored
	if err := h.engine.Recover(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.docker.recovered, []string{"web"}) {
		t.Errorf("recovered = %v, want only the newest web backup", h.docker.recovered)
	}
}

func TestRecoverHonoursOnlyAndDryRun(t *testing.T) {
	h := newHarness(t, testContainer("web"+stamp, "app:latest", "sha256:old", "sha256:aaa", nil))
	if err := h.engine.Recover(context.Background(), []string{"other"}); err != nil {
		t.Fatal(err)
	}
	h.cfg.DryRun = true
	if err := h.engine.Recover(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(h.docker.recovered) != 0 {
		t.Errorf("recovered = %v", h.docker.recovered)
	}
}

func TestShutdownWaitsForJobs(t *testing.T) {
	h := newHarness(t, testContainer("web", "app:latest", "sha256:old", "sha256:aaa", nil))
	block := make(chan struct{})
	h.resolver.block = block
	h.resolver.entered = make(chan struct{})
	job, err := h.engine.StartJob(JobCheck, Options{}, "")
	if err != nil {
		t.Fatal(err)
	}

	<-h.resolver.entered
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := h.engine.Shutdown(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown returned %v while a job was running", err)
	}
	if _, err := h.engine.StartJob(JobCheck, Options{}, ""); !errors.Is(err, ErrShuttingDown) {
		t.Errorf("StartJob during shutdown = %v", err)
	}
	close(block)
	if err := h.engine.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if j, _ := h.engine.Job(job.ID); j.Running() {
		t.Error("job still running after Shutdown")
	}
}

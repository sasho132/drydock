package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

// age pretends the pending update was first seen d ago.
func (h *harness) age(t *testing.T, d time.Duration) {
	t.Helper()
	p, ok := h.store.PendingFor("web")
	if !ok {
		t.Fatal("nothing pending")
	}
	p.DetectedAt = time.Now().Add(-d)
	if err := h.store.SetPending(p); err != nil {
		t.Fatal(err)
	}
}

func TestMinAgeDelaysUpdates(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.min-age": "1d"})
	for _, opts := range []Options{{}, {Force: true, Scheduled: true}} {
		got := h.run(t, opts)["web"]
		if got.Status != state.StatusPending || !strings.Contains(got.Message, "too new: applies after 24h0m0s") {
			t.Fatalf("%+v: %+v", opts, got)
		}
	}
	if p, _ := h.store.PendingFor("web"); p.Reason != state.PendingReasonMinAge {
		t.Errorf("reason = %q", p.Reason)
	}
	h.age(t, 23*time.Hour)
	if got := h.run(t, Options{})["web"].Status; got != state.StatusPending || h.docker.pullCalls != 0 {
		t.Fatalf("after 23h = %s, pulls = %d", got, h.docker.pullCalls)
	}
	h.age(t, 25*time.Hour)
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("after 25h = %s", got)
	}
}

func TestMinAgeRestartsForANewerImage(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.min-age": "24h"})
	h.run(t, Options{})
	h.age(t, 25*time.Hour)
	h.resolver.result = registry.Result{Digest: "sha256:ccc"} // pushed again
	if got := h.run(t, Options{})["web"].Status; got != state.StatusPending {
		t.Errorf("newer image = %s, want pending", got)
	}
	if p, _ := h.store.PendingFor("web"); time.Since(p.DetectedAt) > time.Minute {
		t.Errorf("the newer image inherited the old one's age: %s", p.DetectedAt)
	}
}

func TestMinAgeCountsFromAnyCheck(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.min-age": "24h"})
	if got := h.run(t, Options{CheckOnly: true})["web"]; got.Status != state.StatusPending {
		t.Fatalf("check = %+v", got)
	}
	if p, _ := h.store.PendingFor("web"); p.Reason != state.PendingReasonMinAge {
		t.Errorf("reason after check = %q", p.Reason)
	}
	h.age(t, 25*time.Hour)
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("update = %s", got)
	}
}

func TestExplicitUpdateSkipsMinAge(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.min-age": "24h"})
	if got := h.run(t, Options{Only: []string{"web"}, Force: true})["web"].Status; got != state.StatusUpdated {
		t.Errorf("forced = %s", got)
	}
}

func TestMinAgeFromConfig(t *testing.T) {
	h := webHarness(t, nil)
	h.cfg.MinAge.Duration = time.Hour
	if got := h.run(t, Options{})["web"].Status; got != state.StatusPending {
		t.Errorf("global min_age = %s", got)
	}
	h.cfg.MinAge.Duration = 0
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("without min_age = %s", got)
	}
}

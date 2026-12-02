package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/state"
)

// span returns a daily window from now+from to now+to, local time.
func span(from, to time.Duration) string {
	now := time.Now()
	return now.Add(from).Format("15:04") + "-" + now.Add(to).Format("15:04")
}

func TestClosedWindowDefersUpdates(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.window": span(2*time.Hour, 3*time.Hour)})
	for _, opts := range []Options{{}, {Force: true, Scheduled: true}, {CheckOnly: true}} {
		got := h.run(t, opts)["web"]
		if got.Status != state.StatusPending {
			t.Fatalf("%+v: %+v", opts, got)
		}
		if !opts.CheckOnly && !strings.Contains(got.Message, "outside the maintenance window") {
			t.Errorf("message = %q", got.Message)
		}
		if p, _ := h.store.PendingFor("web"); p.Reason != state.PendingReasonWindow {
			t.Errorf("%+v: reason = %q", opts, p.Reason)
		}
	}
	if h.docker.pullCalls != 0 {
		t.Error("pulled outside the window")
	}
	if got := h.run(t, Options{Only: []string{"web"}, Force: true})["web"].Status; got != state.StatusUpdated {
		t.Errorf("explicit = %s", got)
	}
}

func TestOpenWindowAllowsUpdates(t *testing.T) {
	h := webHarness(t, map[string]string{"drydock.window": span(-time.Hour, time.Hour)})
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated {
		t.Errorf("status = %s", got)
	}
}

func TestWindowFromConfigAndWakeAt(t *testing.T) {
	h := webHarness(t, nil)
	h.cfg.Window = span(2*time.Hour, 3*time.Hour)
	h.run(t, Options{})
	policies, _, err := h.engine.Managed(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wake := h.engine.WakeAt(policies[0], time.Now())
	if until := time.Until(wake); until < time.Hour || until > 2*time.Hour+time.Minute {
		t.Errorf("wake in %s, want about 2h", until)
	}
	h.cfg.Window = ""
	h.run(t, Options{})
	if wake := h.engine.WakeAt(policies[0], time.Now()); !wake.IsZero() {
		t.Errorf("wake = %s after the update", wake)
	}
}

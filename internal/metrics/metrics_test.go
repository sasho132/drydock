package metrics

import (
	"strings"
	"testing"
	"time"
)

func render(r *Registry) string {
	var b strings.Builder
	r.WritePrometheus(&b)
	return b.String()
}

func TestLastRunTimestampAppearsAfterFirstRun(t *testing.T) {
	r := New()
	if out := render(r); strings.Contains(out, "drydock_last_run_timestamp_seconds") {
		t.Errorf("timestamp exposed before any run:\n%s", out)
	}
	r.ObserveRun(1500 * time.Millisecond)
	out := render(r)
	for _, want := range []string{"\ndrydock_last_run_timestamp_seconds ", "\ndrydock_last_run_duration_seconds 1.5\n", "\ndrydock_runs_total 1\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "timestamp_seconds -") {
		t.Error("negative timestamp")
	}
}

func TestCountersAreLabelled(t *testing.T) {
	r := New()
	r.SetBuildInfo("1.0", "abc")
	r.IncScan("up_to_date")
	r.IncUpdate("failed")
	r.IncUpdate("failed")
	r.IncNotification("sent")
	r.IncRollback()
	r.SetContainers(3)
	r.SetPending(2)
	out := render(r)
	for _, want := range []string{
		`drydock_build_info{version="1.0",commit="abc"} 1`,
		`drydock_scans_total{result="up_to_date"} 1`,
		`drydock_updates_total{result="failed"} 2`,
		`drydock_notifications_total{result="sent"} 1`,
		"drydock_rollbacks_total 1",
		"drydock_containers_managed 3",
		"drydock_pending_updates 2",
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("missing %q", want)
		}
	}
	snap := r.Snapshot()
	snap.Updates["failed"] = 99
	if r.Snapshot().Updates["failed"] != 2 {
		t.Error("Snapshot must be independent")
	}
}

package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/sasho132/drydock/internal/state"
)

// humanDuration writes d in words with at most two units, such as "6 hours"
// or "1 day 12 hours", instead of Go's "36h0m0s".
func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "0 seconds"
	}
	units := []struct {
		name string
		size time.Duration
	}{{"day", 24 * time.Hour}, {"hour", time.Hour}, {"minute", time.Minute}, {"second", time.Second}}
	var parts []string
	for _, u := range units {
		if n := d / u.size; n > 0 && len(parts) < 2 {
			d -= n * u.size
			parts = append(parts, plural(int(n), u.name))
		} else if len(parts) > 0 {
			break // "1 day 30 seconds" says less than "1 day"
		}
	}
	if len(parts) == 0 {
		return "under a second"
	}
	return strings.Join(parts, " ")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// statusLabel turns a recorded status such as "rolled_back" into words.
func statusLabel(status string) string {
	switch state.Status(status) {
	case state.StatusUpdated:
		return "Updated"
	case state.StatusRolledBack:
		return "Rolled back"
	case state.StatusFailed:
		return "Failed"
	case state.StatusUpToDate:
		return "Up to date"
	case state.StatusPending:
		return "Pending"
	case state.StatusSkipped:
		return "Skipped"
	}
	if status == "" {
		return ""
	}
	s := strings.ReplaceAll(status, "_", " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// reasonLabel says why a found update has not been applied.
func reasonLabel(reason string) string {
	switch reason {
	case state.PendingReasonHeld:
		return "On hold"
	case state.PendingReasonDependency:
		return "Waiting for a dependency"
	case state.PendingReasonMinAge:
		return "Too new"
	case state.PendingReasonWindow:
		return "Waiting for its window"
	case state.PendingReasonApproval:
		return "Needs approval"
	case state.PendingReasonMonitorOnly:
		return "Monitor only"
	case state.PendingReasonDryRun:
		return "Dry run"
	}
	return "Update available"
}

// reasonClass picks the badge colour for a pending reason.
func reasonClass(reason string) string {
	switch reason {
	case state.PendingReasonHeld, state.PendingReasonDependency:
		return "warn"
	case state.PendingReasonMinAge, state.PendingReasonWindow, state.PendingReasonApproval:
		return "info"
	case state.PendingReasonMonitorOnly, state.PendingReasonDryRun:
		return "muted"
	}
	return ""
}

// stateClass colours a container's state dot: its health decides when it has
// a healthcheck, otherwise whether it runs.
func stateClass(running bool, health string) string {
	switch {
	case health == "unhealthy":
		return "err"
	case health == "starting":
		return "warn"
	case running:
		return "ok"
	}
	return "muted"
}

// policyHints lists the settings that make a container behave unlike the
// default, for the containers table. Settings its pending update's badge
// already names are left out.
func policyHints(r containerRow) []string {
	var out []string
	if r.Pinned {
		out = append(out, "pinned to a digest")
	}
	if r.MonitorOnly && r.PendingReason != state.PendingReasonMonitorOnly {
		out = append(out, "monitor only")
	}
	if r.Approve && r.PendingReason != state.PendingReasonApproval {
		out = append(out, "needs approval")
	}
	if r.Semver != "" {
		out = append(out, "follows "+r.Semver+" releases")
	}
	if r.Window != "" {
		out = append(out, "window "+r.Window)
	}
	if r.MinAge > 0 {
		out = append(out, "min age "+humanDuration(r.MinAge))
	}
	return out
}

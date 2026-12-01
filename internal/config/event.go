package config

import "strings"

// Event selects which reports a notification sink receives.
type Event string

const (
	// EventSuccess is a run in which nothing failed or was rolled back.
	EventSuccess Event = "success"
	// EventFailure is a run in which something failed or was rolled back, other
	// than by an operator.
	EventFailure Event = "failure"
	// EventUpdate is a run that updated at least one container.
	EventUpdate Event = "update"
	// EventRollback is a run that rolled back at least one container.
	EventRollback Event = "rollback"
)

// ParseEvent reads an event name, ignoring case and surrounding spaces.
func ParseEvent(s string) (Event, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "success":
		return EventSuccess, true
	case "failure", "error":
		return EventFailure, true
	case "update", "updated":
		return EventUpdate, true
	case "rollback", "rolled_back":
		return EventRollback, true
	}
	return "", false
}

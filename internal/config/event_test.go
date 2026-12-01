package config

import (
	"strings"
	"testing"
)

func TestNotificationEventsAreValidated(t *testing.T) {
	check := func(event string) error {
		cfg := Default()
		cfg.Notifications = []Notification{{Type: "json", URL: "http://example.com", Events: []string{"update", event}}}
		return cfg.Validate()
	}
	for _, event := range []string{"success", "failure", "error", "update", "updated", "rollback", "rolled_back", " Failure "} {
		if err := check(event); err != nil {
			t.Errorf("%q: %v", event, err)
		}
	}
	for _, event := range []string{"failures", "failed", ""} {
		err := check(event)
		if err == nil || !strings.Contains(err.Error(), "notifications[0]: unknown event") {
			t.Errorf("%q: err = %v", event, err)
		}
	}
}

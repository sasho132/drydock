package config

import (
	"strings"
	"testing"
)

func TestNotificationValidation(t *testing.T) {
	email := func(edit func(*Notification)) Notification {
		n := Notification{Type: "email", URL: "smtps://mail.example.com", From: "drydock@example.com", To: []string{"ops@example.com"}}
		edit(&n)
		return n
	}
	tests := []struct {
		n    Notification
		want string // empty: valid
	}{
		{Notification{Type: "ntfy", URL: "https://ntfy.sh/topic"}, ""},
		{Notification{Type: "discord", URL: "https://discord.com/api/webhooks/1/x"}, ""},
		{Notification{Type: "slack", URL: "http://localhost:9000/hook"}, ""},
		{email(func(*Notification) {}), ""},
		{email(func(n *Notification) { n.URL = "smtp://mail.example.com:2525"; n.Username = "bot" }), ""},
		{Notification{Type: "pigeon", URL: "https://x"}, "unknown type"},
		{Notification{Type: "ntfy"}, "url is required"},
		{Notification{Type: "ntfy", URL: "ntfy.sh/topic"}, "http:// or https://"},
		{Notification{Type: "webhook", URL: "https://user:pw@example.com"}, ""},
		{email(func(n *Notification) { n.URL = "https://mail.example.com" }), "smtp:// or smtps://"},
		{email(func(n *Notification) { n.URL = "smtp://bot:pw@mail.example.com" }), "not in the url"},
		{email(func(n *Notification) { n.From = "" }), "from"},
		{email(func(n *Notification) { n.To = nil }), "to is required"},
		{email(func(n *Notification) { n.To = []string{"ops@example.com", "not an address"} }), `to "not an address"`},
	}
	for _, tt := range tests {
		cfg := Default()
		cfg.Notifications = []Notification{tt.n}
		err := cfg.Validate()
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%+v: err = %v, want %q", tt.n, err, tt.want)
		}
	}
}

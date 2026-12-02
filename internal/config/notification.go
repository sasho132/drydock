package config

import (
	"fmt"
	"net/mail"
	"net/url"
)

func (n Notification) validate() error {
	schemes := map[string]bool{"http": true, "https": true}
	switch n.Type {
	case "webhook", "json", "slack", "discord", "ntfy":
	case "email":
		schemes = map[string]bool{"smtp": true, "smtps": true}
		if _, err := mail.ParseAddress(n.From); err != nil {
			return fmt.Errorf("from %q: %w", n.From, err)
		}
		if len(n.To) == 0 {
			return fmt.Errorf("to is required")
		}
		for _, to := range n.To {
			if _, err := mail.ParseAddress(to); err != nil {
				return fmt.Errorf("to %q: %w", to, err)
			}
		}
	default:
		return fmt.Errorf("unknown type %q", n.Type)
	}
	if n.URL == "" {
		return fmt.Errorf("url is required")
	}
	u, err := url.Parse(n.URL)
	if err != nil || !schemes[u.Scheme] || u.Hostname() == "" {
		return fmt.Errorf("url must be %s with a host", map[bool]string{true: "smtp:// or smtps://", false: "http:// or https://"}[n.Type == "email"])
	}
	// Webhook URLs may carry basic auth; email has fields for it.
	if n.Type == "email" && u.User != nil {
		return fmt.Errorf("put credentials in username and password, not in the url")
	}
	return nil
}

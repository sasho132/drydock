package notify

import (
	"context"
	"fmt"
	"strings"

	"github.com/sasho132/drydock/internal/config"
)

// slackLimit keeps the attachment text well inside what Slack, Mattermost and
// Rocket.Chat accept, in bytes.
const slackLimit = 3000

// sendSlack posts the report as a summary line and a coloured attachment with
// a section per outcome. Attachments, unlike blocks, also work on
// Slack-compatible servers such as Mattermost and Rocket.Chat.
func (d *Dispatcher) sendSlack(ctx context.Context, cfg config.Notification, r Report) error {
	attachment := map[string]any{
		"color":     fmt.Sprintf("#%06X", r.colour()),
		"fallback":  r.Summary(),
		"text":      r.layout(slackStyle, slackLimit),
		"footer":    footer(r),
		"mrkdwn_in": []string{"text"},
	}
	if !r.StartedAt.IsZero() {
		attachment["ts"] = r.StartedAt.Unix()
	}
	return postJSON(ctx, d, cfg, map[string]any{
		"text":        "*Drydock* · " + slackEscape(r.Title()),
		"attachments": []any{attachment},
	})
}

var slackStyle = textStyle{
	heading: func(title string, n int) string { return fmt.Sprintf("*%s (%d)*", title, n) },
	item: func(res Result) string {
		line := slackCode(shorten(res.Container, 100)) + " · " + slackCode(shorten(res.Image, 120))
		if ids := idChange(res); ids != "" {
			line += " · " + slackCode(ids)
		}
		if why := reason(res); why != "" {
			line += "\n└ " + slackEscape(why)
		}
		return line
	},
	more: func(n int) string { return fmt.Sprintf("… and %d more", n) },
}

func slackCode(s string) string { return "`" + slackEscape(strings.ReplaceAll(s, "`", "'")) + "`" }

// slackEscape escapes the characters Slack reads as links and mentions, so a
// container name or an error can never ping anyone.
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

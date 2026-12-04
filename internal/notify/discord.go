package notify

import (
	"context"
	"fmt"
	"strings"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/version"
)

// Discord limits, in characters: message content, and an embed's description.
// Counting bytes errs on the safe side.
const (
	discordContentLimit     = 2000
	discordDescriptionLimit = 4096
)

// sendDiscord posts the report as one message: a summary line, which is also
// what phone notifications show, and an embed with a section per outcome.
func (d *Dispatcher) sendDiscord(ctx context.Context, cfg config.Notification, r Report) error {
	embed := map[string]any{
		"color":       r.colour(),
		"description": r.layout(discordStyle, discordDescriptionLimit),
		"footer":      map[string]string{"text": footer(r)},
	}
	if !r.StartedAt.IsZero() {
		embed["timestamp"] = r.StartedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	return postJSON(ctx, d, cfg, map[string]any{
		"content": shorten("**Drydock** · "+r.Title(), discordContentLimit),
		"embeds":  []any{embed},
		// Container names must never ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
}

// footer names the version and how long the run took.
func footer(r Report) string {
	s := "Drydock " + version.Version
	if r.Duration != "" {
		s += " · took " + r.Duration
	}
	return s
}

var discordStyle = textStyle{
	heading: func(title string, n int) string { return fmt.Sprintf("**%s (%d)**", title, n) },
	item: func(res Result) string {
		line := discordCode(shorten(res.Container, 100)) + " · " + discordCode(shorten(res.Image, 120))
		if ids := idChange(res); ids != "" {
			line += " · " + discordCode(ids)
		}
		if why := reason(res); why != "" {
			line += "\n└ " + discordMarkdown.Replace(why)
		}
		return line
	},
	more: func(n int) string { return fmt.Sprintf("… and %d more", n) },
}

// discordCode wraps s in inline code, which shows names and images as typed,
// underscores included.
func discordCode(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }

// discordMarkdown stops Discord from formatting an error message.
var discordMarkdown = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "'", "|", `\|`, ">", `\>`)

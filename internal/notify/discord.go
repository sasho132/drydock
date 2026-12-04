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

// Embed colours, by the most serious outcome in the report.
const (
	colourFailed     = 0xE5484D
	colourRolledBack = 0xF5A524
	colourUpdated    = 0x30A46C
	colourWaiting    = 0x3B82F6
	colourQuiet      = 0x6B7A90
)

// discordSections lists the parts of a report in the order they are shown.
var discordSections = []struct {
	status, title string
}{
	{"failed", "Failed"},
	{"rolled_back", "Rolled back"},
	{"updated", "Updated"},
	{"pending", "Waiting"},
}

// sendDiscord posts the report as one message: a summary line, which is also
// what phone notifications show, and an embed with a section per outcome.
func (d *Dispatcher) sendDiscord(ctx context.Context, cfg config.Notification, r Report) error {
	embed := map[string]any{
		"color":       r.colour(),
		"description": r.discordDescription(discordDescriptionLimit),
		"footer":      map[string]string{"text": "Drydock " + version.Version + " · took " + r.Duration},
	}
	if !r.StartedAt.IsZero() {
		embed["timestamp"] = r.StartedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	return postJSON(ctx, d, cfg, map[string]any{
		"content": shorten(r.headline(), discordContentLimit),
		"embeds":  []any{embed},
		// Container names must never ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
}

// headline sums the report up in one line, most serious first.
func (r Report) headline() string {
	var parts []string
	add := func(n int, what string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, what))
		}
	}
	add(r.Failed, "failed")
	if r.Manual && r.RolledBack > 0 {
		add(r.RolledBack, "rolled back on request")
	} else {
		add(r.RolledBack, "rolled back")
	}
	add(r.Updated, "updated")
	add(r.Pending, "waiting")
	if len(parts) == 0 {
		parts = append(parts, "everything up to date")
	}
	line := "**Drydock** · " + strings.Join(parts, " · ")
	if r.DryRun {
		line += " (dry run)"
	}
	return line
}

func (r Report) colour() int {
	switch {
	case r.Failed > 0:
		return colourFailed
	case r.RolledBack > 0:
		return colourRolledBack
	case r.Updated > 0:
		return colourUpdated
	case r.Pending > 0:
		return colourWaiting
	}
	return colourQuiet
}

// discordDescription lists the containers by outcome in at most limit bytes.
// Containers that are up to date are only counted. What does not fit is
// summarised as "… and N more".
func (r Report) discordDescription(limit int) string {
	var blocks []string // a section title, or one container
	for _, sec := range discordSections {
		var items []string
		for _, res := range r.Results {
			if res.Status == sec.status {
				items = append(items, discordItem(res))
			}
		}
		if len(items) == 0 {
			continue
		}
		blocks = append(blocks, fmt.Sprintf("**%s (%d)**", sec.title, len(items)))
		blocks = append(blocks, items...)
	}
	tail := ""
	if r.UpToDate > 0 {
		tail = fmt.Sprintf("Up to date: %d", r.UpToDate)
	}

	var b strings.Builder
	reserve := len(tail) + 40 // room for the tail and "… and N more"
	for i, block := range blocks {
		if b.Len()+len(block)+1 > limit-reserve {
			hidden := 0
			for _, rest := range blocks[i:] {
				if !strings.HasPrefix(rest, "**") {
					hidden++
				}
			}
			fmt.Fprintf(&b, "… and %d more\n", hidden)
			break
		}
		if strings.HasPrefix(block, "**") && b.Len() > 0 {
			b.WriteString("\n") // a blank line before each section
		}
		b.WriteString(block + "\n")
	}
	if tail != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(tail)
	}
	if b.Len() == 0 {
		return "Nothing to report."
	}
	return strings.TrimRight(b.String(), "\n")
}

// discordItem renders one container: its name and image on the first line,
// then what changed or why it did not.
func discordItem(res Result) string {
	line := code(shorten(res.Container, 100)) + " · " + code(shorten(res.Image, 120))
	detail := res.Message
	switch res.Status {
	case "updated":
		if res.OldImageID != "" && res.NewImageID != "" {
			line += " · " + code(shortImageID(res.OldImageID)+" → "+shortImageID(res.NewImageID))
		}
	case "pending":
		// "update available (too new: …)" reads better as just the reason.
		if inner, ok := strings.CutPrefix(detail, "update available ("); ok {
			detail = strings.TrimSuffix(inner, ")")
		}
	}
	if detail != "" {
		line += "\n└ " + escapeMarkdown(shorten(detail, maxMessage))
	}
	return line
}

// code wraps s in Discord's inline code, which shows names and images as
// typed, underscores included.
func code(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }

func shortImageID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

var markdown = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "'", "|", `\|`, ">", `\>`)

// escapeMarkdown stops Discord from formatting an error message.
func escapeMarkdown(s string) string { return markdown.Replace(s) }

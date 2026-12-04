package notify

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Colours of the outcomes, used by Discord, Slack and email.
const (
	colourFailed     = 0xE5484D
	colourRolledBack = 0xF5A524
	colourUpdated    = 0x30A46C
	colourWaiting    = 0x3B82F6
	colourQuiet      = 0x6B7A90
)

const (
	// maxMessage keeps one verbose error from crowding out other containers.
	maxMessage = 300
	// moreReserve is room for the "… and N more" line and the up to date count.
	moreReserve = 60
)

// outcomes lists the parts of a report in the order they are shown. Containers
// that are up to date are only counted.
var outcomes = []struct {
	status, title string
	colour        int
}{
	{"failed", "Failed", colourFailed},
	{"rolled_back", "Rolled back", colourRolledBack},
	{"updated", "Updated", colourUpdated},
	{"pending", "Waiting", colourWaiting},
}

// section is the containers with one outcome.
type section struct {
	title   string
	colour  int
	results []Result
}

// sections groups the results by outcome, skipping empty ones.
func (r Report) sections() []section {
	var out []section
	for _, o := range outcomes {
		s := section{title: o.title, colour: o.colour}
		for _, res := range r.Results {
			if res.Status == o.status {
				s.results = append(s.results, res)
			}
		}
		if len(s.results) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// Title sums the report up in one line, most serious first, such as
// "1 failed · 2 updated".
func (r Report) Title() string {
	var parts []string
	add := func(n int, what string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, what))
		}
	}
	add(r.Failed, "failed")
	if r.Manual {
		add(r.RolledBack, "rolled back on request")
	} else {
		add(r.RolledBack, "rolled back")
	}
	add(r.Updated, "updated")
	add(r.Pending, "waiting")
	title := strings.Join(parts, " · ")
	if title == "" {
		title = "Everything up to date"
	}
	if r.DryRun {
		title += " (dry run)"
	}
	return title
}

// Summary is the title with the sender's name, for subjects and phone
// notifications.
func (r Report) Summary() string { return "Drydock: " + r.Title() }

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

func (r Report) upToDate() string {
	if r.UpToDate == 0 {
		return ""
	}
	return fmt.Sprintf("Up to date: %d", r.UpToDate)
}

// reason says why a container did not update, or what happened to it.
func reason(res Result) string {
	msg := res.Message
	// "update available (too new: …)" reads better as just the reason.
	if inner, ok := strings.CutPrefix(msg, "update available ("); ok && res.Status == "pending" {
		msg = strings.TrimSuffix(inner, ")")
	}
	return shorten(msg, maxMessage)
}

// idChange is "old → new" for an updated container, or "".
func idChange(res Result) string {
	if res.Status != "updated" || res.OldImageID == "" || res.NewImageID == "" {
		return ""
	}
	return shortImageID(res.OldImageID) + " → " + shortImageID(res.NewImageID)
}

func shortImageID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// textStyle says how a text channel marks up a report.
type textStyle struct {
	heading func(title string, n int) string
	item    func(Result) string
	more    func(n int) string
}

// layout renders the sections in at most limit bytes: a heading per outcome,
// a blank line between them, and the up to date count last. What does not fit
// is summarised as "… and N more".
func (r Report) layout(st textStyle, limit int) string {
	type block struct {
		text    string
		heading bool
	}
	var blocks []block
	for _, s := range r.sections() {
		blocks = append(blocks, block{st.heading(s.title, len(s.results)), true})
		for _, res := range s.results {
			blocks = append(blocks, block{st.item(res), false})
		}
	}

	var b strings.Builder
	for i, bl := range blocks {
		if b.Len()+len(bl.text)+2 > limit-moreReserve {
			hidden := 0
			for _, rest := range blocks[i:] {
				if !rest.heading {
					hidden++
				}
			}
			b.WriteString(st.more(hidden) + "\n")
			break
		}
		if bl.heading && b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(bl.text + "\n")
	}
	if tail := r.upToDate(); tail != "" {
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

// plainStyle is for channels without markup: ntfy and the text part of email.
var plainStyle = textStyle{
	heading: func(title string, n int) string { return fmt.Sprintf("%s (%d)", title, n) },
	item: func(res Result) string {
		line := "  • " + shorten(res.Container, 100) + " · " + shorten(res.Image, 120)
		for _, d := range []string{idChange(res), reason(res)} {
			if d != "" {
				line += "\n    " + d
			}
		}
		return line
	},
	more: func(n int) string { return fmt.Sprintf("  … and %d more", n) },
}

// Text renders the report as plain text in at most limit bytes.
func (r Report) Text(limit int) string { return r.layout(plainStyle, limit) }

// shorten cuts s to at most limit bytes without splitting a character.
func shorten(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const ellipsis = "…"
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}

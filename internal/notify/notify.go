// Package notify delivers update reports to webhooks, Slack-compatible
// endpoints, or a generic JSON receiver.
package notify

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/version"
)

// Result is the notifiable outcome for one container.
type Result struct {
	Container  string `json:"container"`
	Image      string `json:"image"`
	Status     string `json:"status"`
	OldImageID string `json:"old_image_id,omitempty"`
	NewImageID string `json:"new_image_id,omitempty"`
	Message    string `json:"message,omitempty"`
	RolledBack bool   `json:"rolled_back,omitempty"`
}

// Report is the payload sent to every sink.
type Report struct {
	Host      string    `json:"host,omitempty"`
	StartedAt time.Time `json:"started_at"`
	Duration  string    `json:"duration"`
	DryRun    bool      `json:"dry_run"`
	// Manual marks a rollback an operator asked for, as opposed to one caused
	// by a failing update.
	Manual     bool     `json:"manual,omitempty"`
	Updated    int      `json:"updated"`
	Failed     int      `json:"failed"`
	RolledBack int      `json:"rolled_back"`
	UpToDate   int      `json:"up_to_date"`
	Pending    int      `json:"pending"`
	Results    []Result `json:"results"`
}

// Summary renders a one-line human summary.
func (r Report) Summary() string {
	parts := []string{fmt.Sprintf("drydock: %d updated, %d failed", r.Updated, r.Failed)}
	if r.RolledBack > 0 {
		parts = append(parts, fmt.Sprintf("%d rolled back", r.RolledBack))
	}
	if r.Pending > 0 {
		parts = append(parts, fmt.Sprintf("%d pending", r.Pending))
	}
	if r.Manual {
		parts = append(parts, "manual rollback")
	}
	if r.DryRun {
		parts = append(parts, "dry run")
	}
	return strings.Join(parts, ", ")
}

const (
	// maxText is Slack's limit for the text of a section block. Longer
	// messages are rejected as a whole. Counting bytes errs on the safe side.
	maxText = 3000
	// maxMessage keeps one verbose error from crowding out other containers.
	maxMessage = 300
	// moreReserve is room for the "... and N more" line.
	moreReserve = 40
)

// severity orders results so that the ones needing attention come first and
// survive truncation.
var severity = map[string]int{"failed": 0, "rolled_back": 1, "updated": 2, "pending": 3}

// Text renders a multi-line human-readable report of at most maxText bytes.
// Results needing attention come first; the rest is summarised if it does not
// fit.
func (r Report) Text() string {
	rank := func(res Result) int {
		if n, ok := severity[res.Status]; ok {
			return n
		}
		return len(severity)
	}
	results := slices.Clone(r.Results)
	slices.SortStableFunc(results, func(a, b Result) int { return cmp.Compare(rank(a), rank(b)) })

	lines := make([]string, len(results))
	total := 0
	for i, res := range results {
		lines[i] = fmt.Sprintf("\n  - %s (%s): %s", shorten(res.Container, maxMessage), shorten(res.Image, maxMessage), res.Status)
		if res.Message != "" {
			lines[i] += " - " + shorten(res.Message, maxMessage)
		}
		total += len(lines[i])
	}

	var b strings.Builder
	b.WriteString(r.Summary() + " in " + r.Duration)
	if b.Len()+total <= maxText {
		for _, line := range lines {
			b.WriteString(line)
		}
		return b.String()
	}
	for i, line := range lines {
		if b.Len()+len(line) > maxText-moreReserve {
			fmt.Fprintf(&b, "\n  ... and %d more", len(lines)-i)
			break
		}
		b.WriteString(line)
	}
	return b.String()
}

// shorten cuts s to at most limit bytes without splitting a character.
func shorten(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const ellipsis = "..."
	cut := limit - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}

// Dispatcher fans a report out to all configured sinks.
type Dispatcher struct {
	sinks []sink
	log   *slog.Logger
	http  *http.Client

	// OnResult, when set, is called with ResultSent or ResultFailed for every
	// delivery.
	OnResult func(result string)
}

// Delivery results reported to OnResult.
const (
	ResultSent   = "sent"
	ResultFailed = "failed"
)

type sink struct {
	cfg config.Notification
}

// New builds a dispatcher. Invalid sinks are skipped with a warning.
func New(cfgs []config.Notification, log *slog.Logger) *Dispatcher {
	if log == nil {
		log = slog.Default()
	}
	d := &Dispatcher{log: log, http: &http.Client{Timeout: 15 * time.Second}}
	for _, c := range cfgs {
		switch c.Type {
		case "webhook", "json", "slack":
			d.sinks = append(d.sinks, sink{cfg: c})
		default:
			log.Warn("ignoring unknown notification type", "type", c.Type)
		}
	}
	return d
}

// Enabled reports whether any sink is configured.
func (d *Dispatcher) Enabled() bool { return d != nil && len(d.sinks) > 0 }

// Send delivers the report. Failures are logged and counted, never fatal.
func (d *Dispatcher) Send(ctx context.Context, r Report) {
	if !d.Enabled() {
		return
	}
	for _, s := range d.sinks {
		if !s.wants(r) {
			continue
		}
		result := ResultSent
		if err := d.sendOne(ctx, s.cfg, r); err != nil {
			result = ResultFailed
			d.log.Warn("notification failed", "type", s.cfg.Type, "error", err)
		}
		if d.OnResult != nil {
			d.OnResult(result)
		}
	}
}

func (s sink) wants(r Report) bool {
	if len(s.cfg.Events) == 0 {
		return true
	}
	// A rolled back update is a failed one, even though the service survived.
	// A rollback someone asked for is not.
	failed := r.Failed > 0 || (r.RolledBack > 0 && !r.Manual)
	for _, name := range s.cfg.Events {
		var match bool
		switch event, _ := config.ParseEvent(name); event {
		case config.EventSuccess:
			match = !failed
		case config.EventFailure:
			match = failed
		case config.EventUpdate:
			match = r.Updated > 0
		case config.EventRollback:
			match = r.RolledBack > 0
		}
		if match {
			return true
		}
	}
	return false
}

func (d *Dispatcher) sendOne(ctx context.Context, cfg config.Notification, r Report) error {
	var payload any = r
	if cfg.Type == "slack" {
		payload = map[string]any{
			"text": r.Text(),
			"blocks": []map[string]any{
				{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": "*" + r.Summary() + "*"}},
				{"type": "section", "text": map[string]string{"type": "plain_text", "text": r.Text()}},
			},
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())
	for k, v := range cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("endpoint returned %s", resp.Status)
	}
	return nil
}

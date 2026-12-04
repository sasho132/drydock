// Package notify delivers update reports to Discord, Slack, ntfy, email, or a
// generic JSON receiver.
package notify

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/sasho132/drydock/internal/config"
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

// Dispatcher fans a report out to all configured sinks.
type Dispatcher struct {
	sinks []sink
	log   *slog.Logger
	http  *http.Client
	roots certPool // trusted CAs for email; nil means the system's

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
		case "webhook", "json", "slack", "discord", "ntfy", "email":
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

// failed reports whether the run needs attention. A rolled back update is a
// failed one, even though the service survived; a rollback someone asked for
// is not.
func (r Report) failed() bool { return r.Failed > 0 || (r.RolledBack > 0 && !r.Manual) }

func (s sink) wants(r Report) bool {
	if len(s.cfg.Events) == 0 {
		return true
	}
	failed := r.failed()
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
	switch cfg.Type {
	case "slack":
		return d.sendSlack(ctx, cfg, r)
	case "discord":
		return d.sendDiscord(ctx, cfg, r)
	case "ntfy":
		return d.sendNtfy(ctx, cfg, r)
	case "email":
		return d.sendEmail(ctx, cfg, r)
	default: // webhook, json
		return postJSON(ctx, d, cfg, r)
	}
}

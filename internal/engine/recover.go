package engine

import (
	"context"
	"sort"
	"time"

	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/policy"
	"github.com/sasho132/drydock/internal/state"
)

// Recover resolves updates that a crash or a kill cut short. Such an update
// leaves the previous container stopped, under its backup name or still under
// its own, possibly with nothing running in its place. It is meant to run once at startup, before
// the first cycle.
func (e *Engine) Recover(ctx context.Context, only []string) error {
	if e.cfg.DryRun {
		return nil
	}
	unlock, err := e.lockRun(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	started := time.Now()
	containers, err := e.docker.List(ctx)
	if err != nil {
		return err
	}

	type parked struct {
		info   model.Backup
		backup *model.Container
	}
	var found []parked
	for _, c := range containers {
		if info, ok := model.ParseBackupName(c.Name()); ok {
			found = append(found, parked{info, c})
		}
	}
	// Newest first: only the latest backup of a container can be the one an
	// interrupted update left behind.
	sort.Slice(found, func(i, j int) bool { return found[i].info.ParkedAt.After(found[j].info.ParkedAt) })

	report := &Report{StartedAt: started.UTC()}
	stops := e.store.Stops()
	var handled []string // container IDs
	seen := map[string]bool{}
	for _, f := range found {
		if ctx.Err() != nil {
			break
		}
		name := f.info.Original
		log := e.log.With("container", name, "backup", f.backup.Name())
		if f.info.Legacy {
			log.Warn("backup container from an older release; restore or remove it manually")
			continue
		}
		if seen[name] {
			log.Warn("older backup container left in place; remove it when it is no longer needed")
			continue
		}
		seen[name] = true

		// Policy depends on the name, so evaluate it under the original one.
		original := *f.backup
		original.Inspect.Name = "/" + name
		p, ok := policy.Recoverable(&original, e.cfg)
		if !ok && stops[name].ContainerID == f.backup.ID() {
			// This instance parked it, for example for a manual rollback of a
			// monitor-only container, so it must also bring it back.
			p, _ = policy.Resolve(&original, e.cfg)
			ok = true
		}
		if !ok {
			log.Debug("backup container is not managed by this instance")
			continue
		}
		if kept, _ := policy.Filter([]policy.Policy{p}, only); len(kept) == 0 {
			continue
		}

		log.Warn("found an interrupted update; recovering")
		action, err := e.docker.RecoverBackup(ctx, f.backup, name, docker.RecreateOptions{
			Rollback: p.Rollback,
			Health: docker.HealthOptions{
				Timeout: p.HealthTimeout, Settle: p.Settle, Port: p.HealthPort, URL: p.HealthURL,
			},
		})
		out := Outcome{
			Container:  name,
			Image:      original.ImageRef(),
			OldImageID: original.ImageID(),
			Duration:   time.Since(started),
		}
		var snap *model.Snapshot
		switch {
		case ctx.Err() != nil && action == docker.RecoverSkipped:
			// Interrupted again; the next start picks it up.
			continue
		case err != nil:
			out.Status = state.StatusFailed
			out.Message = "recovering interrupted update: " + err.Error()
			log.Error("could not recover interrupted update", "error", err)
		case action == docker.RecoverFinished:
			handled = append(handled, f.backup.ID())
			out.Status = state.StatusUpdated
			out.Message = "interrupted update finished: replacement is healthy"
			s := original.Snapshot()
			snap = &s
			log.Info(out.Message)
		default:
			handled = append(handled, f.backup.ID())
			out.Status = state.StatusRolledBack
			out.RolledBack = true
			out.Message = "interrupted update undone: previous container restored"
			e.metrics.IncRollback()
			log.Info(out.Message)
		}
		e.metrics.IncUpdate(string(out.Status))
		e.recordWithSnapshot(&original, out, snap, out.Status, out.Message)
		report.Outcomes = append(report.Outcomes, out)
	}
	report.Outcomes = append(report.Outcomes, e.recoverStops(ctx, only, stops, handled)...)
	if len(report.Outcomes) > 0 {
		report.Duration = time.Since(started)
		e.notifyReport(ctx, report)
	}
	return nil
}

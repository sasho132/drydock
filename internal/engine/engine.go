// Package engine orchestrates a full update cycle: discover, plan, pull,
// recreate, verify, roll back, record, and notify.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/metrics"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/notify"
	"github.com/sasho132/drydock/internal/policy"
	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

// Docker is the subset of the Docker runtime the engine needs. It is an
// interface so update logic can be tested without a daemon.
type Docker interface {
	Ping(ctx context.Context) error
	List(ctx context.Context) ([]*model.Container, error)
	Inspect(ctx context.Context, id string) (*model.Container, error)
	Pull(ctx context.Context, ref, auth string) (string, error)
	Recreate(ctx context.Context, c *model.Container, opts docker.RecreateOptions) (docker.RecreateResult, error)
	Rollback(ctx context.Context, current *model.Container, target model.Snapshot, health docker.HealthOptions) (string, error)
	RemoveImage(ctx context.Context, id string) error
	HasImage(ctx context.Context, id string) bool
	Start(ctx context.Context, id string) error
	ImageID(ctx context.Context, ref string) (string, error)
	RecoverBackup(ctx context.Context, backup *model.Container, name string, opts docker.RecreateOptions) (docker.RecoverAction, error)
}

// Resolver resolves remote image digests. Implemented by *registry.Client.
type Resolver interface {
	Resolve(ctx context.Context, ref string, p registry.Platform, known ...string) (registry.Result, error)
	Tags(ctx context.Context, ref string) ([]string, error)
	DockerAuth(ref string) string
}

// Options tune a single run.
type Options struct {
	// CheckOnly resolves digests but never pulls or recreates.
	CheckOnly bool
	// DryRun reports what would change without pulling or recreating.
	DryRun bool
	// Force applies updates that would otherwise require approval. Unless the
	// run is Scheduled it also retries images that are on hold.
	Force bool
	// Scheduled marks a run nobody asked for explicitly.
	Scheduled bool
	// Only restricts the run to the named containers (exact name, ID, or
	// an ID prefix of at least 12 characters).
	Only []string
}

// Outcome is the result for one container in a run.
type Outcome struct {
	Container  string        `json:"container"`
	Image      string        `json:"image"`
	Status     state.Status  `json:"status"`
	Message    string        `json:"message,omitempty"`
	OldImageID string        `json:"old_image_id,omitempty"`
	NewImageID string        `json:"new_image_id,omitempty"`
	OldDigest  string        `json:"old_digest,omitempty"`
	NewDigest  string        `json:"new_digest,omitempty"`
	RolledBack bool          `json:"rolled_back,omitempty"`
	Duration   time.Duration `json:"duration,omitempty"`

	// blocksDependents is set when an update was available but could not be
	// applied, so containers depending on this one must not move ahead of it.
	blocksDependents bool
}

// Report summarises a run.
type Report struct {
	StartedAt time.Time     `json:"started_at"`
	Duration  time.Duration `json:"duration"`
	DryRun    bool          `json:"dry_run"`
	Outcomes  []Outcome     `json:"outcomes"`
	Skipped   int           `json:"skipped"`

	// manual marks a rollback an operator asked for.
	manual bool
}

// Counts returns outcomes grouped by status.
func (r *Report) Counts() map[state.Status]int {
	out := map[state.Status]int{}
	for _, o := range r.Outcomes {
		out[o.Status]++
	}
	return out
}

// Engine runs update cycles.
type Engine struct {
	cfg      *config.Config
	docker   Docker
	resolver Resolver
	store    *state.Store
	notify   *notify.Dispatcher
	metrics  *metrics.Registry
	log      *slog.Logger

	// runMu serialises update cycles and rollbacks so the API and the
	// scheduler can never operate on the same container concurrently.
	runMu sync.Mutex

	// jobs tracks asynchronous runs started from the API and dashboard.
	jobsMu   sync.Mutex
	jobs     map[string]*Job
	jobOrder []string
	closing  bool

	// jobCtx is cancelled by Shutdown; jobWG tracks running jobs.
	jobCtx     context.Context
	cancelJobs context.CancelFunc
	jobWG      sync.WaitGroup
}

// New wires an engine together.
func New(cfg *config.Config, d Docker, r Resolver, st *state.Store, n *notify.Dispatcher, m *metrics.Registry, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	if m == nil {
		m = metrics.New()
	}
	jobCtx, cancelJobs := context.WithCancel(context.Background())
	return &Engine{
		cfg: cfg, docker: d, resolver: r, store: st, notify: n, metrics: m, log: log,
		jobCtx: jobCtx, cancelJobs: cancelJobs,
	}
}

// lockRun serialises cycles, rollbacks, and recovery, first within this process
// and then against every other process sharing the state file.
func (e *Engine) lockRun(ctx context.Context) (unlock func(), err error) {
	e.runMu.Lock()
	release, err := e.store.Lock(ctx, func() {
		e.log.Info("waiting for another drydock process to finish")
	})
	switch {
	case errors.Is(err, state.ErrLockUnsupported):
		e.log.Warn("running without a lock between processes", "state_file", e.store.Path(), "error", err)
		return e.runMu.Unlock, nil
	case err != nil:
		e.runMu.Unlock()
		return nil, err
	}
	return func() {
		release()
		e.runMu.Unlock()
	}, nil
}

// Run performs one complete cycle.
func (e *Engine) Run(ctx context.Context, opts Options) (*Report, error) {
	unlock, err := e.lockRun(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	started := time.Now()
	containers, err := e.docker.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}

	policies, skipped := policy.Select(containers, e.cfg)
	policies, unmatched := policy.Filter(policies, opts.Only)
	for _, name := range unmatched {
		e.log.Warn("no managed container matches this name or ID", "only", name)
	}
	e.metrics.SetContainers(len(policies))
	e.metrics.SetPending(len(e.store.Pending()))

	e.log.Info("scan starting",
		"managed", len(policies),
		"skipped", len(skipped),
		"only", opts.Only,
		"dry_run", opts.DryRun || e.cfg.DryRun,
		"check_only", opts.CheckOnly,
	)
	for _, s := range skipped {
		e.log.Debug("container not managed", "container", s.Container.Name(), "reason", s.String())
	}

	levels, err := policy.Plan(policies)
	if err != nil {
		return nil, fmt.Errorf("plan updates: %w", err)
	}

	// Levels are sequential; containers inside a level run concurrently.
	var outcomes []Outcome
	blocked := map[string]string{} // container -> dependency that failed
	for _, level := range levels {
		if err := ctx.Err(); err != nil {
			break
		}
		for _, p := range level {
			for _, dep := range p.Requires {
				if cause, ok := blocked[dep]; ok {
					blocked[p.Container.Name()] = cause
					break
				}
			}
		}
		results := e.runLevel(ctx, level, opts, blocked)
		for _, o := range results {
			if o.blocksDependents {
				blocked[o.Container] = o.Container
			}
		}
		outcomes = append(outcomes, results...)
	}

	report := &Report{
		StartedAt: started.UTC(),
		Duration:  time.Since(started),
		DryRun:    opts.DryRun || e.cfg.DryRun,
		Outcomes:  outcomes,
		Skipped:   len(skipped),
	}
	sort.SliceStable(report.Outcomes, func(i, j int) bool {
		return report.Outcomes[i].Container < report.Outcomes[j].Container
	})

	e.metrics.ObserveRun(report.Duration)
	e.metrics.SetPending(len(e.store.Pending()))
	e.notifyReport(ctx, report)
	return report, nil
}

// runLevel processes one level. blocked is only read.
func (e *Engine) runLevel(ctx context.Context, level policy.Level, opts Options, blocked map[string]string) []Outcome {
	sem := make(chan struct{}, max(e.cfg.Concurrency, 1))
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		outcomes []Outcome
	)
	for _, p := range level {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				mu.Lock()
				outcomes = append(outcomes, Outcome{
					Container: p.Container.Name(),
					Image:     p.Container.ImageRef(),
					Status:    state.StatusFailed,
					Message:   ctx.Err().Error(),
				})
				mu.Unlock()
				return
			}
			o := e.process(ctx, p, opts, blocked[p.Container.Name()])
			mu.Lock()
			outcomes = append(outcomes, o)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return outcomes
}

// process handles one container. blockedBy names a dependency whose update
// failed, or is empty.
func (e *Engine) process(ctx context.Context, p policy.Policy, opts Options, blockedBy string) (out Outcome) {
	start := time.Now()
	c := p.Container
	out = Outcome{Container: c.Name(), Image: c.ImageRef(), OldImageID: c.ImageID()}

	repeated := false
	finish := func(status state.Status, msg string, snap *model.Snapshot) Outcome {
		out.Status = status
		out.Message = msg
		out.Duration = time.Since(start)
		level := slog.LevelInfo
		if status == state.StatusFailed || status == state.StatusRolledBack {
			level = slog.LevelWarn
		}
		e.log.Log(ctx, level, "container processed",
			"container", out.Container, "image", out.Image, "status", status, "message", msg,
			"duration", out.Duration.Round(time.Millisecond))
		e.metrics.IncUpdate(string(status))
		// History is an audit trail of changes, not of every scan. Keep it to
		// events an operator may need to investigate or reverse.
		if !repeated && (status == state.StatusUpdated || status == state.StatusFailed || status == state.StatusRolledBack) {
			e.recordWithSnapshot(c, out, snap, status, msg)
		}
		return out
	}
	// unchanged reports a failure that did not touch the container.
	unchanged := func(msg string) Outcome {
		repeated = e.repeats(c.Name(), msg)
		return finish(state.StatusFailed, msg, nil)
	}

	if c.Pinned() {
		e.metrics.IncScan("pinned")
		return finish(state.StatusUpToDate, "image is digest-pinned; it can never move", nil)
	}

	cand, upToDate, err := e.candidate(ctx, p)
	if err != nil {
		e.metrics.IncScan("error")
		return unchanged(err.Error())
	}
	out.NewDigest = cand.remote.Digest
	out.OldDigest = strings.Join(c.LocalDigests(), ",")
	digests := []string{cand.remote.Digest, cand.remote.PlatformDigest}

	if upToDate {
		e.metrics.IncScan("up_to_date")
		_ = e.store.TrackImage(c.Name(), c.ImageID())
		// The container already runs this image, so any pending record or hold
		// for it is stale (for example after an external update).
		_ = e.store.ClearPending(c.Name())
		_ = e.store.ReleaseHold(c.Name(), digests, c.ImageID())
		return finish(state.StatusUpToDate, cand.note, nil)
	}
	e.metrics.IncScan("update_available")

	hold, held := e.store.Held(c.Name(), digests, cand.imageID)
	// Only someone asking for this update may skip the safeguards.
	explicit := opts.Force && !opts.Scheduled
	retryHeld := explicit
	ready := e.readyAt(c.Name(), cand, p.MinAge)
	young := time.Now().Before(ready)
	closed := !p.Window.Contains(time.Now())

	dry := opts.DryRun || e.cfg.DryRun
	reason := state.PendingReasonCheck
	switch {
	case p.MonitorOnly:
		reason = state.PendingReasonMonitorOnly
	case dry:
		reason = state.PendingReasonDryRun
	case held:
		reason = state.PendingReasonHeld
	case young:
		reason = state.PendingReasonMinAge
	case closed:
		reason = state.PendingReasonWindow
	case p.Approve:
		reason = state.PendingReasonApproval
	}
	pending := func(reason, why string) Outcome {
		_ = e.recordPending(c, cand, reason)
		if cand.tag != "" {
			why = "to " + cand.tag + ", " + why
		}
		return finish(state.StatusPending, "update available ("+why+")", nil)
	}
	onHold := func(h state.Hold) Outcome {
		out.blocksDependents = h.Reason == state.HoldFailed
		return pending(state.PendingReasonHeld, holdMessage(h))
	}
	switch {
	case opts.CheckOnly:
		return pending(reason, "check only")
	case dry:
		return pending(reason, "dry run")
	case p.MonitorOnly:
		return pending(reason, "monitor only")
	case held && !retryHeld:
		return onHold(hold)
	case blockedBy != "":
		return pending(state.PendingReasonDependency, "waiting for "+blockedBy+", whose update failed")
	case young && !explicit:
		return pending(state.PendingReasonMinAge, fmt.Sprintf("too new: applies after %s, at %s",
			p.MinAge, ready.UTC().Format("2006-01-02 15:04 UTC")))
	case closed && !explicit:
		return pending(state.PendingReasonWindow, "outside the maintenance window "+strconv.Quote(p.Window.String())+
			", which opens at "+p.Window.Next(time.Now()).Format("2006-01-02 15:04 MST"))
	case p.Approve && !opts.Force:
		return pending(reason, "awaiting approval")
	}

	target := c.ImageRef()
	if cand.ref != "" {
		target = cand.ref
	}
	newID := cand.imageID
	if newID == "" {
		newID, err = e.docker.Pull(ctx, target, e.resolver.DockerAuth(target))
		if err != nil {
			out.blocksDependents = true
			return unchanged("pull: " + err.Error())
		}
		// Under another tag the same image is still a move to that tag.
		if newID == c.ImageID() && cand.ref == "" {
			_ = e.store.TrackImage(c.Name(), newID)
			_ = e.store.ClearPending(c.Name())
			return finish(state.StatusUpToDate, "tag moved but image content is unchanged", nil)
		}
		// The same image can be published under another digest.
		if h, ok := e.store.Held(c.Name(), nil, newID); ok && !retryHeld {
			return onHold(h)
		}
	}

	// Re-inspect immediately before replacing: the container may have been
	// restarted manually, and its current image ID drives the decision.
	if fresh, err := e.docker.Inspect(ctx, c.ID()); err == nil {
		c = fresh
	}

	health := docker.HealthOptions{
		Timeout: p.HealthTimeout,
		Settle:  p.Settle,
		Port:    p.HealthPort,
		URL:     p.HealthURL,
	}
	if err := e.beginStop(c, p.StopTimeout); err != nil {
		out.blocksDependents = true
		return unchanged(err.Error())
	}
	res, err := e.docker.Recreate(ctx, c, docker.RecreateOptions{
		ImageRef:      target,
		ImageID:       newID,
		StopTimeout:   p.StopTimeout,
		Rollback:      p.Rollback,
		Health:        health,
		RemoveVolumes: e.cfg.RemoveVolumes,
	})
	e.endStop(ctx, c, err != nil)
	if err != nil {
		out.blocksDependents = true
		status := state.StatusFailed
		if res.RolledBack {
			status = state.StatusRolledBack
			e.metrics.IncRollback()
		}
		// Do not cause the same outage again next cycle. An interrupted update
		// or a moving tag says nothing about the image itself.
		if res.RolledBack && ctx.Err() == nil && !errors.Is(err, docker.ErrImageChanged) {
			e.hold(c.Name(), state.Hold{Digests: digests, ImageID: newID, Reason: state.HoldFailed})
			_ = e.recordPending(c, cand, state.PendingReasonHeld)
		}
		out.RolledBack = res.RolledBack
		out.NewImageID = newID
		var snap *model.Snapshot
		if res.Snapshot.ContainerID != "" {
			s := res.Snapshot
			snap = &s
		}
		return finish(status, err.Error(), snap)
	}

	// Success: remember both image IDs for rollback and pruning.
	out.NewImageID = newID
	_ = e.store.TrackImage(c.Name(), newID)
	_ = e.store.TrackImage(c.Name(), res.Snapshot.ImageID)
	_ = e.store.ClearPending(c.Name())
	_ = e.store.ReleaseHold(c.Name(), digests, newID)
	e.pruneImages(ctx, c.Name(), p.Cleanup)

	snap := res.Snapshot
	e.log.Info("container updated",
		"container", c.Name(), "image", c.ImageRef(),
		"old_image", short(res.Snapshot.ImageID), "new_image", short(newID), "new_tag", cand.tag)
	msg := ""
	if cand.tag != "" {
		msg = "moved to tag " + cand.tag
	}
	return finish(state.StatusUpdated, msg, &snap)
}

func (e *Engine) recordWithSnapshot(c *model.Container, out Outcome, snap *model.Snapshot, status state.Status, msg string) {
	entry := state.Entry{
		Time:        time.Now().UTC(),
		Container:   c.Name(),
		ContainerID: c.ID(),
		Image:       c.ImageRef(),
		OldImageID:  out.OldImageID,
		NewImageID:  out.NewImageID,
		OldDigest:   out.OldDigest,
		NewDigest:   out.NewDigest,
		Status:      status,
		Message:     msg,
		RolledBack:  out.RolledBack,
		DurationMS:  out.Duration.Milliseconds(),
		Snapshot:    snap,
	}
	if err := e.store.Append(entry); err != nil {
		e.log.Error("could not persist history", "container", c.Name(), "error", err)
	}
}

// candidate describes the image a container would be updated to.
type candidate struct {
	remote registry.Result
	// imageID is set when the image is already present locally, in which case
	// nothing is pulled.
	imageID string
	// note explains an up-to-date result.
	note string
	// ref and tag are set when the update moves the container to another
	// tag; otherwise it follows its own.
	ref, tag string
}

// candidate finds the image p's container should run and whether it already
// does. With no-pull the registry is never contacted: the container follows
// whatever image its tag refers to locally.
func (e *Engine) candidate(ctx context.Context, p policy.Policy) (cand candidate, upToDate bool, err error) {
	c := p.Container
	if p.NoPull {
		id, err := e.docker.ImageID(ctx, c.ImageRef())
		if errors.Is(err, docker.ErrNotFound) {
			return candidate{note: "no-pull: tag is not present locally"}, true, nil
		}
		if err != nil {
			return candidate{}, false, fmt.Errorf("local image check: %w", err)
		}
		return candidate{imageID: id}, id == c.ImageID(), nil
	}
	osName, arch, variant := c.Platform()
	platform := registry.Platform{OS: osName, Arch: arch, Variant: variant}
	if p.Semver != "" {
		if newer, ok, err := e.newerTag(ctx, p, platform); err != nil || ok {
			return newer, false, err
		}
	}
	remote, err := e.resolver.Resolve(ctx, c.ImageRef(), platform, c.LocalDigests()...)
	if err != nil {
		return candidate{}, false, fmt.Errorf("registry check: %w", err)
	}
	return candidate{remote: remote}, digestsMatch(c.LocalDigests(), remote), nil
}

// repeatWindow is how long an ongoing failure is represented by a single
// history entry.
const repeatWindow = 24 * time.Hour

// repeats reports whether msg continues the failure recorded last, such as a
// registry that stays unreachable. The details may vary between attempts, so
// only the kind before the first colon is compared.
func (e *Engine) repeats(container, msg string) bool {
	last, ok := e.store.Last(container)
	if !ok || last.Status != state.StatusFailed || time.Since(last.Time) > repeatWindow {
		return false
	}
	was, _, _ := strings.Cut(last.Message, ":")
	is, _, _ := strings.Cut(msg, ":")
	return was == is
}

// WakeAt returns when a check of p's container could next apply the update
// it found waiting for its minimum age or maintenance window, or the zero
// time if there is none.
func (e *Engine) WakeAt(p policy.Policy, now time.Time) time.Time {
	pend, ok := e.store.PendingFor(p.Container.Name())
	if !ok {
		return time.Time{}
	}
	switch pend.Reason {
	case state.PendingReasonMinAge:
		return p.Window.Next(pend.DetectedAt.Add(p.MinAge))
	case state.PendingReasonWindow:
		return p.Window.Next(now)
	}
	return time.Time{}
}

// readyAt returns when the candidate image has been known for minAge. Age
// counts from the first check that found it, because the build date in an
// image can be anything (reproducible builds use 1970).
func (e *Engine) readyAt(container string, cand candidate, minAge time.Duration) time.Time {
	if minAge <= 0 {
		return time.Time{}
	}
	first := time.Now()
	if p, ok := e.store.PendingFor(container); ok &&
		p.NewDigest == cand.remote.Digest && p.NewImageID == cand.imageID {
		first = p.DetectedAt
	}
	return first.Add(minAge)
}

// hold stops an image from being applied to a container again automatically.
func (e *Engine) hold(container string, h state.Hold) {
	h.Digests = slices.DeleteFunc(h.Digests, func(d string) bool { return d == "" })
	if err := e.store.AddHold(container, h); err != nil {
		e.log.Error("could not persist hold", "container", container, "error", err)
	}
}

func holdMessage(h state.Hold) string {
	if h.Reason == state.HoldRolledBack {
		return "on hold: this image was rolled back manually"
	}
	return "on hold: a previous update to this image failed"
}

func (e *Engine) recordPending(c *model.Container, cand candidate, reason string) error {
	return e.store.SetPending(state.Pending{
		Container:  c.Name(),
		Image:      c.ImageRef(),
		OldImageID: c.ImageID(),
		NewImageID: cand.imageID,
		NewImage:   cand.ref,
		NewDigest:  cand.remote.Digest,
		Reason:     reason,
	})
}

func (e *Engine) pruneImages(ctx context.Context, container string, cleanup bool) {
	if !cleanup {
		return
	}
	// Always retain the currently running image plus keep_images previous ones.
	keep := max(e.cfg.KeepImages, 0) + 1
	drop := e.store.ImagesToPrune(container, keep)
	for _, id := range drop {
		if err := e.docker.RemoveImage(ctx, id); err != nil {
			e.log.Warn("could not prune old image", "container", container, "image", short(id), "error", err)
			continue
		}
		e.store.ForgetImage(container, id)
		e.log.Debug("pruned old image", "container", container, "image", short(id))
	}
	if err := e.store.Save(); err != nil {
		e.log.Warn("could not save state after pruning", "error", err)
	}
}

// Rollback restores the container to the state before its last successful
// update.
func (e *Engine) Rollback(ctx context.Context, name string) (out Outcome, err error) {
	out = Outcome{Container: name}
	unlock, err := e.lockRun(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	start := time.Now()

	entry, ok := e.store.LastSuccessful(name)
	if !ok || entry.Snapshot == nil {
		return out, fmt.Errorf("no rollback point found for %q", name)
	}

	containers, err := e.docker.List(ctx)
	if err != nil {
		return out, err
	}
	var current *model.Container
	for _, c := range containers {
		if c.Name() == name {
			current = c
			break
		}
	}
	if current == nil {
		return out, fmt.Errorf("container %q not found", name)
	}
	out.Image = current.ImageRef()
	out.OldImageID = current.ImageID()
	out.NewImageID = entry.Snapshot.ImageID

	p, perr := policy.Resolve(current, e.cfg)
	if perr != nil {
		e.log.Warn("using default policy for rollback due to bad labels", "container", name, "error", perr)
	}
	preRollback := current.Snapshot()
	health := docker.HealthOptions{Timeout: p.HealthTimeout, Settle: p.Settle, Port: p.HealthPort, URL: p.HealthURL}
	if err := e.beginStop(current, docker.RollbackStopTimeout); err != nil {
		return out, err
	}
	// Report every attempt, also a failed one.
	defer func() {
		e.notifyReport(ctx, &Report{StartedAt: start.UTC(), Duration: out.Duration, Outcomes: []Outcome{out}, manual: true})
	}()
	_, err = e.docker.Rollback(ctx, current, *entry.Snapshot, health)
	e.endStop(ctx, current, err != nil)
	if err != nil {
		out.Status = state.StatusFailed
		out.Message = err.Error()
		out.Duration = time.Since(start)
		e.recordWithSnapshot(current, out, nil, state.StatusFailed, out.Message)
		e.metrics.IncUpdate("failed")
		return out, err
	}

	out.Status = state.StatusRolledBack
	out.Message = "rolled back to image " + short(entry.Snapshot.ImageID)
	out.Duration = time.Since(start)
	// Keep the state we rolled back *from* so the operation can be inspected
	// (and, if desired, reversed) later.
	e.recordWithSnapshot(current, out, &preRollback, state.StatusRolledBack, out.Message)
	// Without a hold the next cycle would reapply what was just undone. When
	// the image did not change there is nothing to hold.
	if current.ImageID() != entry.Snapshot.ImageID {
		e.hold(current.Name(), state.Hold{
			Digests: current.LocalDigests(), ImageID: current.ImageID(), Reason: state.HoldRolledBack,
		})
	}
	// The update that produced this pending entry is no longer applied, so
	// the stale approval must not linger on the dashboard.
	_ = e.store.ClearPending(current.Name())
	e.metrics.IncRollback()
	e.metrics.IncUpdate(string(state.StatusRolledBack))
	e.log.Info("container rolled back", "container", name, "image", short(entry.Snapshot.ImageID))
	return out, nil
}

// Ready reports whether the Docker daemon is reachable.
func (e *Engine) Ready(ctx context.Context) error { return e.docker.Ping(ctx) }

// Managed returns the containers drydock would manage, without network calls.
func (e *Engine) Managed(ctx context.Context) ([]policy.Policy, int, error) {
	containers, err := e.docker.List(ctx)
	if err != nil {
		return nil, 0, err
	}
	policies, skipped := policy.Select(containers, e.cfg)
	return policies, len(skipped), nil
}

// Containers lists containers with their resolved policy, without performing
// any registry requests. Used by the API.
func (e *Engine) Containers(ctx context.Context) ([]ContainerView, error) {
	containers, err := e.docker.List(ctx)
	if err != nil {
		return nil, err
	}
	policies, _ := policy.Select(containers, e.cfg)
	byName := make(map[string]policy.Policy, len(policies))
	for _, p := range policies {
		byName[p.Container.Name()] = p
	}
	views := make([]ContainerView, 0, len(containers))
	for _, c := range containers {
		v := ContainerView{
			Name:         c.Name(),
			ID:           c.ID(),
			Image:        c.ImageRef(),
			ImageID:      c.ImageID(),
			Digests:      c.LocalDigests(),
			Labels:       c.Labels(),
			Networks:     networkNames(c),
			Status:       c.Status(),
			Health:       c.Health(),
			Running:      c.Running(),
			RestartCount: c.RestartCount(),
			Created:      c.Created(),
			Pinned:       c.Pinned(),
			AutoRemove:   c.AutoRemove(),
			StopSignal:   c.StopSignal(),
		}
		if p, ok := byName[c.Name()]; ok {
			v.Managed = true
			v.MonitorOnly = p.MonitorOnly
			v.Approve = p.Approve
			v.Rollback = p.Rollback
			v.Cleanup = p.Cleanup
			v.Schedule = p.Schedule
			v.Priority = p.Priority
			v.DependsOn = p.DependsOn
			v.HealthPort = p.HealthPort
			v.HealthURL = p.HealthURL
			v.StopTimeout = int(p.StopTimeout.Seconds())
			v.HealthTimeout = int(p.HealthTimeout.Seconds())
			v.MinAge = int(p.MinAge.Seconds())
			v.Window = p.Window.String()
			v.Semver = string(p.Semver)
		}
		views = append(views, v)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Name < views[j].Name })
	return views, nil
}

// ContainerView is the API-facing representation of a container.
type ContainerView struct {
	Name          string            `json:"name"`
	ID            string            `json:"id"`
	Image         string            `json:"image"`
	ImageID       string            `json:"image_id"`
	Digests       []string          `json:"digests,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Networks      []string          `json:"networks,omitempty"`
	Status        string            `json:"status"`
	Health        string            `json:"health"`
	Running       bool              `json:"running"`
	RestartCount  int               `json:"restart_count"`
	Created       time.Time         `json:"created"`
	Pinned        bool              `json:"pinned"`
	AutoRemove    bool              `json:"auto_remove"`
	StopSignal    string            `json:"stop_signal,omitempty"`
	Managed       bool              `json:"managed"`
	MonitorOnly   bool              `json:"monitor_only"`
	Approve       bool              `json:"approve"`
	Rollback      bool              `json:"rollback"`
	Cleanup       bool              `json:"cleanup"`
	Schedule      string            `json:"schedule,omitempty"`
	Priority      int               `json:"priority"`
	DependsOn     []string          `json:"depends_on,omitempty"`
	HealthPort    int               `json:"health_port,omitempty"`
	HealthURL     string            `json:"health_url,omitempty"`
	StopTimeout   int               `json:"stop_timeout_seconds"`
	HealthTimeout int               `json:"health_timeout_seconds"`
	MinAge        int               `json:"min_age_seconds,omitempty"`
	Window        string            `json:"window,omitempty"`
	Semver        string            `json:"semver,omitempty"`
}

// History returns recent history entries.
func (e *Engine) History(limit int) []state.Entry { return e.store.History(limit) }

// Pending returns updates awaiting approval.
func (e *Engine) Pending() []state.Pending { return e.store.Pending() }

// ClearLastChange hides the dashboard's last change of the named containers,
// or of all containers when none are named.
func (e *Engine) ClearLastChange(containers ...string) error {
	return e.store.ClearLastChange(containers...)
}

// LastChangeCleared returns when each container's last change was cleared.
func (e *Engine) LastChangeCleared() map[string]time.Time { return e.store.LastChangeCleared() }

// Metrics returns the metrics registry.
func (e *Engine) Metrics() *metrics.Registry { return e.metrics }

// Config returns the configuration the engine was built with.
func (e *Engine) Config() *config.Config { return e.cfg }

func networkNames(c *model.Container) []string {
	if c.Inspect.NetworkSettings == nil {
		return nil
	}
	out := make([]string, 0, len(c.Inspect.NetworkSettings.Networks))
	for name := range c.Inspect.NetworkSettings.Networks {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (e *Engine) notifyReport(ctx context.Context, r *Report) {
	if !e.notify.Enabled() {
		return
	}
	nr := notify.Report{
		StartedAt: r.StartedAt,
		Duration:  r.Duration.Round(time.Millisecond).String(),
		DryRun:    r.DryRun,
		Manual:    r.manual,
	}
	for _, o := range r.Outcomes {
		switch o.Status {
		case state.StatusUpdated:
			nr.Updated++
		case state.StatusFailed:
			nr.Failed++
		case state.StatusRolledBack:
			nr.RolledBack++
		case state.StatusPending:
			nr.Pending++
		case state.StatusUpToDate:
			nr.UpToDate++
		}
		nr.Results = append(nr.Results, notify.Result{
			Container:  o.Container,
			Image:      o.Image,
			Status:     string(o.Status),
			OldImageID: o.OldImageID,
			NewImageID: o.NewImageID,
			Message:    o.Message,
			RolledBack: o.RolledBack,
		})
	}
	// A run cut short by shutdown is exactly the one worth reporting, so the
	// notification outlives ctx.
	nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	e.notify.Send(nctx, nr)
}

// digestsMatch compares local repo digests against the remote index digest and
// the platform-specific digest.
func digestsMatch(local []string, remote registry.Result) bool {
	if len(local) == 0 {
		return false
	}
	for _, d := range local {
		if remote.Digest != "" && d == remote.Digest {
			return true
		}
		if remote.PlatformDigest != "" && d == remote.PlatformDigest {
			return true
		}
	}
	return false
}

func short(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

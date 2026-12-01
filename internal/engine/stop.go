package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/sasho132/drydock/internal/docker"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/policy"
	"github.com/sasho132/drydock/internal/state"
)

const (
	// stopGrace is how far past its timeout a stop may still take effect.
	stopGrace = 10 * time.Second
	// stopSlack allows for small differences between the clocks involved.
	stopSlack = 2 * time.Second
	stopPoll  = time.Second
)

// beginStop records that c is about to be stopped. An operation that cannot be
// recorded cannot be recovered either, so it must not start.
func (e *Engine) beginStop(c *model.Container, timeout time.Duration) error {
	if !c.Running() {
		return nil
	}
	stop := state.Stop{ContainerID: c.ID(), At: time.Now().UTC(), Timeout: timeout}
	if err := e.store.BeginStop(c.Name(), stop); err != nil {
		return fmt.Errorf("not stopping %s because it could not be recorded: %w", c.Name(), err)
	}
	return nil
}

// endStop removes the record, unless the operation failed and left the
// container stopped; the next start then tries again.
func (e *Engine) endStop(ctx context.Context, c *model.Container, failed bool) {
	if failed {
		ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		now, err := e.docker.Inspect(ictx, c.ID())
		if err != nil && !errors.Is(err, docker.ErrNotFound) {
			return
		}
		if err == nil && now.Name() == c.Name() && !now.Running() {
			return
		}
	}
	if err := e.store.EndStop(c.Name()); err != nil {
		e.log.Warn("could not clear stop record", "container", c.Name(), "error", err)
	}
}

// recoverStops starts containers that a killed operation had stopped but not
// yet parked. handled lists the IDs already dealt with through their backup.
// Policy does not matter here: whatever this instance stopped, it starts again.
func (e *Engine) recoverStops(ctx context.Context, only []string, stops map[string]state.Stop, handled []string) (outcomes []Outcome) {
	for _, name := range slices.Sorted(maps.Keys(stops)) {
		stop := stops[name]
		if ctx.Err() != nil {
			return outcomes
		}
		log := e.log.With("container", name)
		clear := func() {
			if err := e.store.EndStop(name); err != nil {
				log.Warn("could not clear stop record", "error", err)
			}
		}
		if slices.Contains(handled, stop.ContainerID) {
			clear()
			continue
		}
		c, err := e.docker.Inspect(ctx, stop.ContainerID)
		if errors.Is(err, docker.ErrNotFound) {
			clear() // replaced or removed
			continue
		}
		if err != nil {
			log.Warn("could not inspect container of an interrupted update", "error", err)
			continue
		}
		if _, parked := model.ParseBackupName(c.Name()); parked {
			continue // not recovered yet; try again at the next start
		}
		if c.Name() != name {
			clear()
			continue
		}
		if kept, _ := policy.Filter([]policy.Policy{{Container: c}}, only); len(kept) == 0 {
			continue
		}

		// Docker carries on with a stop after the client has gone.
		if c, err = e.awaitStop(ctx, c, stop); err != nil {
			if !errors.Is(err, docker.ErrNotFound) {
				log.Warn("could not follow an interrupted stop", "error", err)
				continue
			}
			clear()
			continue
		}
		if c.Running() {
			clear()
			continue
		}
		if !stoppedBy(c, stop) {
			log.Warn("container of an interrupted update was stopped at another time; leaving it alone")
			clear()
			continue
		}

		out := Outcome{Container: name, Image: c.ImageRef(), OldImageID: c.ImageID()}
		start := time.Now()
		if err := e.docker.Start(ctx, c.ID()); err != nil {
			out.Status = state.StatusFailed
			out.Message = "recovering interrupted update: " + err.Error()
			log.Error("could not start container stopped by an interrupted update", "error", err)
		} else {
			clear()
			out.Status = state.StatusRolledBack
			out.RolledBack = true
			out.Message = "interrupted update undone: container started again"
			e.metrics.IncRollback()
			log.Info(out.Message)
		}
		out.Duration = time.Since(start)
		e.metrics.IncUpdate(string(out.Status))
		e.recordWithSnapshot(c, out, nil, out.Status, out.Message)
		outcomes = append(outcomes, out)
	}
	return outcomes
}

// awaitStop waits until c has stopped or the recorded stop can no longer take
// effect, and returns its latest state.
func (e *Engine) awaitStop(ctx context.Context, c *model.Container, stop state.Stop) (*model.Container, error) {
	deadline := stop.At.Add(stop.Timeout + stopGrace)
	for first := true; c.Running() && time.Now().Before(deadline); first = false {
		if first {
			e.log.Info("waiting for an interrupted stop", "container", c.Name(), "until", deadline)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(stopPoll):
		}
		var err error
		if c, err = e.docker.Inspect(ctx, c.ID()); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// stoppedBy reports whether c exited while the recorded stop was in effect. A
// container that exited at any other time was stopped by someone else.
func stoppedBy(c *model.Container, stop state.Stop) bool {
	at := c.FinishedAt()
	return c.Status() == "exited" &&
		!at.Before(stop.At.Add(-stopSlack)) &&
		!at.After(stop.At.Add(stop.Timeout+stopGrace))
}

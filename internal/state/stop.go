package state

import (
	"maps"
	"time"
)

// Stop records that a container is about to be stopped as part of an update or
// rollback. It is removed when the operation ends, so one that is still there
// at startup belongs to an operation that was killed.
type Stop struct {
	ContainerID string        `json:"container_id"`
	At          time.Time     `json:"at"`
	Timeout     time.Duration `json:"timeout"`
}

// BeginStop records a stop. The container must not be stopped if this fails.
func (s *Store) BeginStop(container string, stop Stop) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return err
	}
	if s.data.Stopping == nil {
		s.data.Stopping = map[string]Stop{}
	}
	s.data.Stopping[container] = stop
	return s.saveLocked()
}

// EndStop removes the record made by BeginStop.
func (s *Store) EndStop(container string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return err
	}
	if _, ok := s.data.Stopping[container]; !ok {
		return nil
	}
	delete(s.data.Stopping, container)
	return s.saveLocked()
}

// Stops returns all recorded stops by container name.
func (s *Store) Stops() map[string]Stop {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.refreshLocked() // on error, answer from memory
	return maps.Clone(s.data.Stopping)
}

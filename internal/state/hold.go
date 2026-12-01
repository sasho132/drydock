package state

import (
	"slices"
	"time"
)

// Reasons an image is held back.
const (
	// HoldFailed means an update to the image was rolled back automatically.
	HoldFailed = "failed"
	// HoldRolledBack means an operator rolled back from the image.
	HoldRolledBack = "rolled-back"
)

// maxHolds bounds the holds kept per container.
const maxHolds = 10

// Hold is an image that must not be applied to a container again unless an
// operator asks for it.
type Hold struct {
	Digests []string  `json:"digests,omitempty"`
	ImageID string    `json:"image_id,omitempty"`
	Reason  string    `json:"reason"`
	At      time.Time `json:"at"`
}

func (h Hold) covers(digests []string, imageID string) bool {
	if imageID != "" && imageID == h.ImageID {
		return true
	}
	return slices.ContainsFunc(digests, func(d string) bool {
		return d != "" && slices.Contains(h.Digests, d)
	})
}

// AddHold records a hold, replacing any that covers the same image.
func (s *Store) AddHold(container string, h Hold) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return err
	}
	if h.At.IsZero() {
		h.At = time.Now().UTC()
	}
	s.releaseLocked(container, h.Digests, h.ImageID)
	holds := append(s.data.Held[container], h)
	if len(holds) > maxHolds {
		holds = holds[len(holds)-maxHolds:]
	}
	if s.data.Held == nil {
		s.data.Held = map[string][]Hold{}
	}
	s.data.Held[container] = holds
	return s.saveLocked()
}

// Held returns the hold covering an image, identified by any of its digests or
// its local ID.
func (s *Store) Held(container string, digests []string, imageID string) (Hold, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.refreshLocked() // on error, answer from memory
	for _, h := range s.data.Held[container] {
		if h.covers(digests, imageID) {
			return h, true
		}
	}
	return Hold{}, false
}

// ReleaseHold drops the holds covering an image, for example because it is now
// running successfully.
func (s *Store) ReleaseHold(container string, digests []string, imageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshLocked(); err != nil {
		return err
	}
	if !s.releaseLocked(container, digests, imageID) {
		return nil
	}
	return s.saveLocked()
}

func (s *Store) releaseLocked(container string, digests []string, imageID string) bool {
	before := s.data.Held[container]
	var kept []Hold
	for _, h := range before {
		if !h.covers(digests, imageID) {
			kept = append(kept, h)
		}
	}
	if len(kept) == len(before) {
		return false
	}
	if len(kept) == 0 {
		delete(s.data.Held, container)
	} else {
		s.data.Held[container] = kept
	}
	return true
}

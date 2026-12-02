package state

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestHolds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddHold("web", Hold{Digests: []string{"d1"}, ImageID: "i1", Reason: HoldFailed}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddHold("web", Hold{ImageID: "i2", Reason: HoldRolledBack}); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(path); err != nil { // holds survive a restart
		t.Fatal(err)
	}
	held := func(container, digest, id string) bool {
		_, ok := s.Held(container, []string{digest, ""}, id)
		return ok
	}
	if !held("web", "d1", "") || !held("web", "", "i1") || !held("web", "", "i2") {
		t.Error("hold not found")
	}
	if held("web", "d2", "i3") || held("web", "", "") || held("db", "d1", "i1") {
		t.Error("unrelated image is on hold")
	}
	if err := s.ReleaseHold("web", []string{"d1"}, ""); err != nil {
		t.Fatal(err)
	}
	if held("web", "d1", "i1") || !held("web", "", "i2") {
		t.Error("release must drop exactly the matching hold")
	}
	for i := range maxHolds + 5 {
		if err := s.AddHold("web", Hold{ImageID: fmt.Sprint("n", i), Reason: HoldFailed}); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.data.Held["web"]); n != maxHolds || !held("web", "", fmt.Sprint("n", maxHolds+4)) {
		t.Errorf("holds = %d, want the newest %d", n, maxHolds)
	}
}

func TestPendingKeepsFirstSeen(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	first := time.Now().Add(-time.Hour).UTC()
	set := func(p Pending) time.Time {
		t.Helper()
		if err := s.SetPending(p); err != nil {
			t.Fatal(err)
		}
		got, _ := s.PendingFor("web")
		return got.DetectedAt
	}
	set(Pending{Container: "web", NewDigest: "d1", Reason: PendingReasonCheck, DetectedAt: first})
	if got := set(Pending{Container: "web", NewDigest: "d1", Reason: PendingReasonApproval}); !got.Equal(first) {
		t.Errorf("same image, new reason: %s", got)
	}
	if got := set(Pending{Container: "web", NewDigest: "d2"}); got.Equal(first) {
		t.Error("a different image kept the old time")
	}
}

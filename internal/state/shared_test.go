package state

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/model"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStoresSeeEachOthersChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	daemon, cli := open(t, path), open(t, path)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(daemon.Append(Entry{Container: "web", Status: StatusUpdated}))
	must(cli.Append(Entry{Container: "db", Status: StatusUpdated}))
	must(cli.AddHold("db", Hold{ImageID: "bad", Reason: HoldFailed}))
	if _, ok := daemon.Held("db", nil, "bad"); !ok {
		t.Error("daemon does not see the hold")
	}
	must(daemon.SetPending(Pending{Container: "web"}))
	must(daemon.TrackImage("web", "i1"))

	for name, s := range map[string]*Store{"daemon": daemon, "cli": cli, "fresh": open(t, path)} {
		_, held := s.Held("db", nil, "bad")
		if len(s.History(0)) != 2 || len(s.Pending()) != 1 || !held {
			t.Errorf("%s: history = %d, pending = %d, held = %v", name, len(s.History(0)), len(s.Pending()), held)
		}
	}
}

func TestDamagedFileIsNotOverwritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := open(t, path)
	if err := s.Append(Entry{Container: "web", Status: StatusUpdated}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{damaged by hand"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"Append":       s.Append(Entry{Container: "db"}),
		"SetPending":   s.SetPending(Pending{Container: "db"}),
		"ClearPending": s.ClearPending("db"),
		"TrackImage":   s.TrackImage("db", "i"),
		"AddHold":      s.AddHold("db", Hold{ImageID: "i"}),
		"Save":         s.Save(),
	} {
		if err == nil {
			t.Errorf("%s succeeded", name)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != "{damaged by hand" {
		t.Errorf("file was overwritten: %s", b)
	}
	if len(s.History(0)) != 1 {
		t.Error("history in memory was lost")
	}
}

func lockable(t *testing.T) *Store {
	t.Helper()
	s := open(t, filepath.Join(t.TempDir(), "state.json"))
	release, err := s.Lock(context.Background(), nil)
	if errors.Is(err, ErrLockUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	release()
	return s
}

func TestLockExcludesAndHonoursContext(t *testing.T) {
	a := lockable(t)
	b := open(t, a.Path())
	release, err := a.Lock(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	waits := 0
	if _, err := b.Lock(ctx, func() { waits++ }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second lock = %v", err)
	}
	if waits != 1 {
		t.Errorf("waiting called %d times, want once", waits)
	}
	time.AfterFunc(300*time.Millisecond, release)
	again, err := b.Lock(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestLockSerialisesWriters(t *testing.T) {
	path := lockable(t).Path()
	const writers, rounds = 4, 5
	var wg sync.WaitGroup
	for w := range writers {
		s := open(t, path)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range rounds {
				release, err := s.Lock(context.Background(), nil)
				if err != nil {
					t.Error(err)
					return
				}
				if err := s.Append(Entry{Container: fmt.Sprint(w, i), Status: StatusUpdated}); err != nil {
					t.Error(err)
				}
				release()
			}
		}()
	}
	wg.Wait()
	if got := len(open(t, path).History(0)); got != writers*rounds {
		t.Errorf("history = %d, want %d", got, writers*rounds)
	}
}

// TestLockHelper is not a test: it holds the lock until it is killed.
func TestLockHelper(t *testing.T) {
	path := os.Getenv("DRYDOCK_TEST_LOCK")
	if path == "" {
		t.Skip("helper process")
	}
	release, err := open(t, path).Lock(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	fmt.Println("locked")
	time.Sleep(time.Minute)
}

func TestLockIsReleasedWhenProcessIsKilled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no file locking")
	}
	s := lockable(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelper$", "-test.v")
	cmd.Env = append(os.Environ(), "DRYDOCK_TEST_LOCK="+s.Path())
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	locked := false
	for sc := bufio.NewScanner(out); sc.Scan(); {
		if sc.Text() == "locked" {
			locked = true
			break
		}
	}
	if !locked {
		t.Fatal("helper did not take the lock")
	}
	short, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if _, err := s.Lock(short, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock while held by another process = %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := s.Lock(ctx, nil)
	if err != nil {
		t.Fatalf("lock after kill = %v", err)
	}
	release()
}

func TestTrimKeepsRollbackPoints(t *testing.T) {
	point := func(c, id string) Entry {
		return Entry{ID: id, Container: c, Status: StatusUpdated, Snapshot: &model.Snapshot{ImageID: id}}
	}
	history := []Entry{point("db", "db-old"), point("db", "db-new"), point("web", "web")}
	for i := range 10 {
		history = append(history, Entry{ID: fmt.Sprint("f", i), Container: "db", Status: StatusFailed})
	}
	ids := func(entries []Entry) (out string) {
		for _, e := range entries {
			out += e.ID + " "
		}
		return out
	}
	if got := ids(trim(history, 5, 10)); got != "db-new web f7 f8 f9 " {
		t.Errorf("trim = %s", got)
	}
	// Protection is bounded, newest first.
	if got := ids(trim(history, 5, 1)); got != "web f6 f7 f8 f9 " {
		t.Errorf("bounded trim = %s", got)
	}
	if got := trim(history, len(history), 1); len(got) != len(history) {
		t.Error("nothing should be trimmed within the limit")
	}
}

func TestRollbackPointSurvivesManyFailures(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "state.json"))
	s.data.History = []Entry{{Container: "web", Status: StatusUpdated, Snapshot: &model.Snapshot{ImageID: "old"}}}
	for range maxHistory + 10 {
		s.data.History = append(s.data.History, Entry{Container: "db", Status: StatusFailed})
	}
	if err := s.Append(Entry{Container: "db", Status: StatusFailed}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.LastSuccessful("web"); !ok || len(s.data.History) != maxHistory {
		t.Errorf("rollback point kept = %v, history = %d", ok, len(s.data.History))
	}
}

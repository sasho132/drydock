package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/sasho132/drydock/internal/model"
)

const parkedName = "web_drydock_backup_1796154179000000000"

type fakeContainer struct {
	id, name, status, health string
	interval                 time.Duration
}

// fakeDaemon implements just enough of the Docker API for the recreate
// protocol, including unique names, so leftovers are detected.
type fakeDaemon struct {
	mu         sync.Mutex
	containers map[string]*fakeContainer
	lastCreate map[string]any

	newHealth  string
	exitOnBoot bool
	startErr   bool
	stopErr    bool // stops the container, then reports failure
	renameErr  bool
	onStop     func()
	onStart    func(id string)
}

var versionPrefix = regexp.MustCompile(`^/v[0-9.]+`)

func (f *fakeDaemon) find(key string) *fakeContainer {
	for _, c := range f.containers {
		if c.id == key || c.name == key {
			return c
		}
	}
	return nil
}

func (f *fakeDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := versionPrefix.ReplaceAllString(r.URL.Path, "")
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(code int, msg string) { reply(code, map[string]string{"message": msg}) }

	switch {
	case path == "/_ping":
		w.Header().Set("Api-Version", "1.47")
		return
	case strings.HasPrefix(path, "/images/"):
		reply(200, map[string]string{"Id": "sha256:old"})
		return
	case path == "/containers/create":
		name := r.URL.Query().Get("name")
		if f.find(name) != nil {
			fail(409, "name already in use")
			return
		}
		f.lastCreate = nil
		_ = json.NewDecoder(r.Body).Decode(&f.lastCreate)
		f.containers["new"] = &fakeContainer{id: "new", name: name, status: "created"}
		reply(201, map[string]any{"Id": "new", "Warnings": []string{}})
		return
	}

	parts := strings.Split(strings.Trim(path, "/"), "/")
	c := f.find(parts[1])
	if c == nil {
		fail(404, "No such container")
		return
	}
	action := ""
	if len(parts) > 2 {
		action = parts[2]
	}
	switch {
	case r.Method == http.MethodDelete:
		delete(f.containers, c.id)
		w.WriteHeader(204)
	case action == "json":
		st := map[string]any{"Status": c.status, "Running": c.status == "running"}
		if c.health != "" {
			st["Health"] = map[string]string{"Status": c.health}
		}
		cfg := map[string]any{}
		if c.interval > 0 {
			cfg["Healthcheck"] = map[string]any{"Interval": c.interval, "Timeout": time.Millisecond}
		}
		reply(200, map[string]any{"Id": c.id, "Name": "/" + c.name, "Image": "sha256:" + c.id, "State": st, "Config": cfg, "HostConfig": map[string]any{}})
	case action == "stop":
		c.status = "exited"
		if f.onStop != nil {
			f.onStop()
		}
		if f.stopErr {
			fail(500, "stop failed")
			return
		}
		w.WriteHeader(204)
	case action == "start":
		if c.id == "new" && f.startErr {
			fail(500, "exec not found")
			return
		}
		c.status = "running"
		if c.id == "new" {
			c.health = f.newHealth
			if f.exitOnBoot {
				c.status = "exited"
			}
		}
		if f.onStart != nil {
			f.onStart(c.id)
		}
		w.WriteHeader(204)
	case action == "rename":
		name := r.URL.Query().Get("name")
		if f.renameErr || f.find(name) != nil {
			fail(409, "name already in use")
			return
		}
		c.name = name
		w.WriteHeader(204)
	default:
		fail(501, fmt.Sprintf("unexpected %s %s", r.Method, path))
	}
}

func newTestRuntime(t *testing.T, f *fakeDaemon) *Runtime {
	t.Helper()
	if f.containers == nil {
		f.containers = map[string]*fakeContainer{"old": {id: "old", name: "web", status: "running"}}
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	r, err := New("tcp://"+strings.TrimPrefix(srv.URL, "http://"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func oldContainer() *model.Container {
	return &model.Container{Inspect: container.InspectResponse{
		ID: "old", Name: "/web", Image: "sha256:old",
		Config:     &container.Config{Image: "app:latest"},
		HostConfig: &container.HostConfig{},
		State:      &container.State{Running: true, Status: "running"},
		Mounts:     []container.MountPoint{{Type: mount.TypeVolume, Name: "anon", Destination: "/data", RW: true}},
	}}
}

func options() RecreateOptions {
	return RecreateOptions{
		ImageRef: "app:latest", ImageID: "sha256:new", StopTimeout: time.Second, Rollback: true,
		Health: HealthOptions{Timeout: 2 * time.Second, Settle: 50 * time.Millisecond},
	}
}

// assertOnly verifies that id is the only container, running as "web".
func assertOnly(t *testing.T, f *fakeDaemon, id string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.containers[id]
	if len(f.containers) != 1 || c == nil || c.name != "web" || c.status != "running" {
		for _, c := range f.containers {
			t.Logf("container %+v", *c)
		}
		t.Fatalf("want only %q, running as web", id)
	}
}

func TestRecreateSuccess(t *testing.T) {
	f := &fakeDaemon{}
	res, err := newTestRuntime(t, f).Recreate(context.Background(), oldContainer(), options())
	if err != nil || res.RolledBack {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	assertOnly(t, f, "new")
	if got := fmt.Sprint(f.lastCreate["HostConfig"].(map[string]any)["Binds"]); got != "[anon:/data]" {
		t.Errorf("Binds = %s, anonymous volume must follow the container", got)
	}
}

func TestRecreateRestoresOnFailure(t *testing.T) {
	tests := map[string]struct {
		daemon     *fakeDaemon
		rolledBack bool
	}{
		"start fails":         {&fakeDaemon{startErr: true}, true},
		"unhealthy":           {&fakeDaemon{newHealth: "unhealthy"}, true},
		"never gets healthy":  {&fakeDaemon{newHealth: "starting"}, true},
		"exits":               {&fakeDaemon{exitOnBoot: true}, true},
		"stop reports error":  {&fakeDaemon{stopErr: true}, false},
		"rename is refused":   {&fakeDaemon{renameErr: true}, false},
		"image moved in time": {&fakeDaemon{}, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			opts := options()
			if name == "image moved in time" {
				opts.ImageID = "sha256:other"
			}
			res, err := newTestRuntime(t, tt.daemon).Recreate(context.Background(), oldContainer(), opts)
			if err == nil || res.RolledBack != tt.rolledBack {
				t.Fatalf("res = %+v, err = %v", res, err)
			}
			assertOnly(t, tt.daemon, "old")
		})
	}
}

func TestRecreateDoesNotClaimFailedRollback(t *testing.T) {
	f := &fakeDaemon{newHealth: "unhealthy"}
	f.onStart = func(id string) { f.renameErr = true } // the backup cannot be renamed back
	res, err := newTestRuntime(t, f).Recreate(context.Background(), oldContainer(), options())
	if err == nil || res.RolledBack {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestRecreateCancelled(t *testing.T) {
	t.Run("before start", func(t *testing.T) {
		f := &fakeDaemon{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := newTestRuntime(t, f).Recreate(ctx, oldContainer(), options()); err == nil {
			t.Fatal("expected an error")
		}
		assertOnly(t, f, "old")
	})
	t.Run("after stop", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		f := &fakeDaemon{onStop: cancel}
		if _, err := newTestRuntime(t, f).Recreate(ctx, oldContainer(), options()); err == nil {
			t.Fatal("expected an error")
		}
		assertOnly(t, f, "old")
	})
	for _, rollback := range []bool{true, false} {
		t.Run(fmt.Sprintf("during verification, rollback=%v", rollback), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			f := &fakeDaemon{newHealth: "starting", onStart: func(id string) {
				if id == "new" {
					cancel()
				}
			}}
			opts := options()
			opts.Rollback = rollback
			res, err := newTestRuntime(t, f).Recreate(ctx, oldContainer(), opts)
			if err == nil || !res.RolledBack {
				t.Fatalf("res = %+v, err = %v", res, err)
			}
			assertOnly(t, f, "old")
		})
	}
}

func TestRollbackRestoresCurrentOnFailure(t *testing.T) {
	for name, f := range map[string]*fakeDaemon{
		"start fails": {startErr: true},
		"unhealthy":   {newHealth: "unhealthy"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newTestRuntime(t, f).Rollback(context.Background(), oldContainer(), oldContainer().Snapshot(), options().Health)
			if err == nil {
				t.Fatal("expected an error")
			}
			assertOnly(t, f, "old")
		})
	}
}

func TestRollbackToOldSnapshotKeepsVolumes(t *testing.T) {
	f := &fakeDaemon{}
	snap := oldContainer().Snapshot()
	snap.HostConfig.Binds = nil // as written by older releases
	if _, err := newTestRuntime(t, f).Rollback(context.Background(), oldContainer(), snap, options().Health); err != nil {
		t.Fatal(err)
	}
	assertOnly(t, f, "new")
	if got := fmt.Sprint(f.lastCreate["HostConfig"].(map[string]any)["Binds"]); got != "[anon:/data]" {
		t.Errorf("Binds = %s", got)
	}
}

func TestWaitHealthyStarting(t *testing.T) {
	f := &fakeDaemon{containers: map[string]*fakeContainer{"new": {id: "new", name: "web", status: "running", health: "starting"}}}
	r := newTestRuntime(t, f)
	opts := HealthOptions{Timeout: 5 * time.Second, Settle: time.Millisecond}

	time.AfterFunc(700*time.Millisecond, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.containers["new"].health = "healthy"
	})
	start := time.Now()
	if err := r.WaitHealthy(context.Background(), "new", opts); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 700*time.Millisecond {
		t.Error("accepted a container whose healthcheck was still starting")
	}
}

func TestWaitHealthyAllowsTimeForFirstProbe(t *testing.T) {
	f := &fakeDaemon{containers: map[string]*fakeContainer{
		"new": {id: "new", name: "web", status: "running", health: "starting", interval: time.Minute},
	}}
	r := newTestRuntime(t, f)
	time.AfterFunc(time.Second, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.containers["new"].health = "healthy"
	})
	if err := r.WaitHealthy(context.Background(), "new", HealthOptions{Timeout: 10 * time.Millisecond, Settle: time.Millisecond}); err != nil {
		t.Fatalf("gave up before the first probe: %v", err)
	}
}

func TestRecoverBackup(t *testing.T) {
	replacement := func(status, health string) *fakeContainer {
		return &fakeContainer{id: "new", name: "web", status: status, health: health}
	}
	tests := map[string]struct {
		replacement *fakeContainer
		noRollback  bool
		want        RecoverAction
		survivor    string // empty: both are left
	}{
		"missing":                {nil, false, RecoverRestored, "old"},
		"never started":          {replacement("created", ""), false, RecoverRestored, "old"},
		"healthy":                {replacement("running", "healthy"), false, RecoverFinished, "new"},
		"unhealthy":              {replacement("running", "unhealthy"), false, RecoverRestored, "old"},
		"unhealthy, no rollback": {replacement("running", "unhealthy"), true, RecoverSkipped, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := &fakeDaemon{containers: map[string]*fakeContainer{"old": {id: "old", name: parkedName, status: "exited"}}}
			if tt.replacement != nil {
				f.containers["new"] = tt.replacement
			}
			backup := oldContainer()
			backup.Inspect.Name = "/" + parkedName
			opts := options()
			opts.Rollback = !tt.noRollback
			got, err := newTestRuntime(t, f).RecoverBackup(context.Background(), backup, "web", opts)
			if got != tt.want || (err != nil) != (tt.want == RecoverSkipped) {
				t.Fatalf("action = %s, err = %v", got, err)
			}
			if tt.survivor != "" {
				assertOnly(t, f, tt.survivor)
			} else if len(f.containers) != 2 {
				t.Errorf("containers = %v, want both untouched", f.containers)
			}
		})
	}
}

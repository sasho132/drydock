//go:build unix

package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/engine"
	"github.com/sasho132/drydock/internal/state"
)

// isolate keeps the developer's own configuration out of a test and returns a
// directory holding the state file.
func isolate(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for _, kv := range os.Environ() {
		if key, _, _ := strings.Cut(kv, "="); strings.HasPrefix(key, "DRYDOCK_") {
			t.Setenv(key, "")
		}
	}
	config := filepath.Join(dir, "drydock.yaml")
	if err := os.WriteFile(config, []byte("interval: 2h\nconcurrency: 3\nlog_level: error\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRYDOCK_CONFIG", config)
	t.Setenv("DRYDOCK_STATE_FILE", filepath.Join(dir, "state.json"))
	t.Chdir(dir)
	return dir
}

// fakeDocker is a daemon without containers.
func fakeDocker(t *testing.T) (host string) {
	t.Helper()
	version := regexp.MustCompile(`^/v[0-9.]+`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		switch version.ReplaceAllString(r.URL.Path, "") {
		case "/_ping":
		case "/containers/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "[]")
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
	t.Cleanup(srv.Close)
	return "tcp://" + strings.TrimPrefix(srv.URL, "http://")
}

// capture runs fn and returns its exit code and standard output.
func capture(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	code := fn()
	w.Close()
	return code, <-done
}

func run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = append([]string{"drydock"}, args...)
	return capture(t, Main)
}

func TestConfigurationLayers(t *testing.T) {
	isolate(t)
	load := func(args ...string) (time.Duration, int) {
		t.Helper()
		c := newCommon("test", io.Discard)
		if err := c.parse(args); err != nil {
			t.Fatal(err)
		}
		cfg, err := c.load()
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Interval.Duration, cfg.Concurrency
	}
	if i, n := load(); i != 2*time.Hour || n != 3 {
		t.Errorf("file = %s, %d", i, n)
	}
	t.Setenv("DRYDOCK_INTERVAL", "3h")
	if i, n := load(); i != 3*time.Hour || n != 3 {
		t.Errorf("environment over file = %s, %d", i, n)
	}
	if i, n := load("--interval", "4h", "--concurrency", "5"); i != 4*time.Hour || n != 5 {
		t.Errorf("flags over environment = %s, %d", i, n)
	}
}

func TestFlagsCanTurnSettingsOff(t *testing.T) {
	isolate(t)
	t.Setenv("DRYDOCK_ROLLBACK", "true")
	t.Setenv("DRYDOCK_MONITOR_ONLY", "true")
	c := newCommon("test", io.Discard)
	if err := c.parse([]string{"--rollback=false", "--monitor-only=false"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := c.load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Rollback || cfg.MonitorOnly {
		t.Errorf("rollback = %v, monitor_only = %v", cfg.Rollback, cfg.MonitorOnly)
	}
}

func TestExitCodes(t *testing.T) {
	isolate(t)
	tests := []struct {
		args []string
		want int
	}{
		{[]string{"help"}, 0},
		{[]string{"version"}, 0},
		{[]string{"validate"}, 0},
		{[]string{"validate", "--schedule", "0 4 * * *"}, 0},
		{[]string{"validate", "--schedule", "whenever"}, 1},
		{[]string{"validate", "--config", "missing.yaml"}, 1},
		{[]string{"validate", "--no-such-flag"}, 2},
		{[]string{"frobnicate"}, 2},
		{[]string{"rollback"}, 2},
		{[]string{"update", "--schedule", "whenever"}, 2},
		{[]string{"update", "--docker-host", "tcp://127.0.0.1:1"}, 1},
	}
	for _, tt := range tests {
		if got, _ := run(t, tt.args...); got != tt.want {
			t.Errorf("drydock %s = %d, want %d", strings.Join(tt.args, " "), got, tt.want)
		}
	}
}

func TestHistoryCommand(t *testing.T) {
	dir := isolate(t)
	store, err := state.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "db"} {
		e := state.Entry{Container: name, Image: name + ":latest", Status: state.StatusUpdated, OldImageID: "sha256:aaaaaaaaaaaaaaaa", NewImageID: "sha256:bbbbbbbbbbbbbbbb"}
		if err := store.Append(e); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	code, out := run(t, "history", "--json", "--limit", "1")
	var body struct{ History []state.Entry }
	if err := json.Unmarshal([]byte(out), &body); err != nil || code != 0 {
		t.Fatalf("code = %d, err = %v, out = %s", code, err, out)
	}
	if len(body.History) != 1 || body.History[0].Container != "db" {
		t.Errorf("history = %+v, want the newest entry", body.History)
	}
	if _, out := run(t, "history"); !strings.Contains(out, "aaaaaaaaaaaa -> bbbbbbbbbbbb") || !strings.Contains(out, "web:latest") {
		t.Errorf("table = %s", out)
	}
}

func TestOneShotCommands(t *testing.T) {
	isolate(t)
	host := fakeDocker(t)
	for _, command := range []string{"check", "update"} {
		code, out := run(t, command, "--docker-host", host, "--json")
		var report engine.Report
		if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 || len(report.Outcomes) != 0 {
			t.Errorf("%s: code = %d, err = %v, out = %s", command, code, err, out)
		}
	}
	// The name may come before or after the flags.
	for _, args := range [][]string{
		{"rollback", "web", "--docker-host", host, "--json"},
		{"rollback", "--docker-host", host, "--json", "web"},
	} {
		code, out := run(t, args...)
		if code != 1 || !strings.Contains(out, `no rollback point found for \"web\"`) {
			t.Errorf("%v: code = %d, out = %s", args, code, out)
		}
	}
	if code, out := run(t, "containers", "--docker-host", host); code != 0 || !strings.HasPrefix(out, "NAME") {
		t.Errorf("containers: code = %d, out = %s", code, out)
	}
}

func TestTimeoutLimitsWaitingForTheLock(t *testing.T) {
	dir := isolate(t)
	host := fakeDocker(t)
	store, err := state.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := store.Lock(context.Background(), nil)
	if err != nil {
		t.Skip(err)
	}
	defer release()
	for _, args := range [][]string{{"rollback", "web"}, {"update"}, {"check"}} {
		start := time.Now()
		code, _ := run(t, append(args, "--docker-host", host, "--timeout", "200ms")...)
		if took := time.Since(start); code != 1 || took > 5*time.Second {
			t.Errorf("%s: code = %d after %s", args[0], code, took)
		}
	}
}

func TestPrintReport(t *testing.T) {
	var b strings.Builder
	report := &engine.Report{DryRun: true, Outcomes: []engine.Outcome{
		{Container: "web", Status: state.StatusPending, Message: "update available (dry run)"},
	}}
	if err := printReport(&b, report, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 checked, 0 updated", "1 pending", "nothing was changed", "(update available (dry run))"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in %s", want, b.String())
		}
	}
}

// TestDaemonLifecycle starts the real daemon, waits for it to become ready,
// probes it like the container healthcheck does, and stops it with SIGTERM.
func TestDaemonLifecycle(t *testing.T) {
	isolate(t)
	host := fakeDocker(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	exited := make(chan int, 1)
	go func() { exited <- runDaemon([]string{"--docker-host", host, "--api", "--api-addr", addr}) }()

	deadline := time.Now().Add(10 * time.Second)
	for probeAPI(context.Background(), addr) != nil {
		select {
		case code := <-exited:
			t.Fatalf("daemon exited early with %d", code)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon never became ready")
		}
	}
	if code := runHealthcheck([]string{"--api", "--api-addr", addr}); code != 0 {
		t.Errorf("healthcheck while running = %d", code)
	}
	resp, err := http.Post("http://"+addr+"/v1/update", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("update without a token configured = %d", resp.StatusCode)
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-exited:
		if code != 0 {
			t.Errorf("exit code = %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("daemon did not stop")
	}
	if code := runHealthcheck([]string{"--api", "--api-addr", addr}); code != 1 {
		t.Errorf("healthcheck after exit = %d", code)
	}
}

package ui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/engine"
	"github.com/sasho132/drydock/internal/metrics"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/state"
)

type fakeService struct {
	containers []engine.ContainerView
	history    []state.Entry
	pending    []state.Pending
	job        engine.Job
	jobOK      bool
	startErr   error

	cleared    map[string]time.Time
	clearCalls [][]string

	startCalls     int
	startKind      engine.JobKind
	startContainer string
	startOpts      engine.Options
}

func (f *fakeService) Ready(context.Context) error { return nil }
func (f *fakeService) Containers(context.Context) ([]engine.ContainerView, error) {
	return f.containers, nil
}
func (f *fakeService) History(int) []state.Entry { return f.history }
func (f *fakeService) Pending() []state.Pending  { return f.pending }
func (f *fakeService) Run(context.Context, engine.Options) (*engine.Report, error) {
	return &engine.Report{}, nil
}
func (f *fakeService) Rollback(context.Context, string) (engine.Outcome, error) {
	return engine.Outcome{}, nil
}
func (f *fakeService) StartJob(kind engine.JobKind, opts engine.Options, container string) (engine.Job, error) {
	f.startCalls++
	f.startKind = kind
	f.startContainer = container
	f.startOpts = opts
	if f.startErr != nil {
		return engine.Job{}, f.startErr
	}
	return engine.Job{ID: "job-1", Kind: kind, Status: engine.JobQueued, Container: container}, nil
}
func (f *fakeService) Job(id string) (engine.Job, bool) {
	if !f.jobOK || id != "job-1" {
		return engine.Job{}, false
	}
	return f.job, true
}
func (f *fakeService) Jobs(int) []engine.Job { return nil }
func (f *fakeService) ClearLastChange(names ...string) error {
	f.clearCalls = append(f.clearCalls, names)
	if f.cleared == nil {
		f.cleared = map[string]time.Time{}
	}
	if len(names) == 0 {
		for _, e := range f.history {
			names = append(names, e.Container)
		}
	}
	for _, n := range names {
		f.cleared[n] = time.Now()
	}
	return nil
}
func (f *fakeService) LastChangeCleared() map[string]time.Time { return f.cleared }
func (f *fakeService) Metrics() *metrics.Registry {
	return metrics.New()
}

func fixture() *fakeService {
	now := time.Now()
	return &fakeService{
		containers: []engine.ContainerView{{
			Name: "web", ID: "web-id", Image: "app:latest", ImageID: "sha256:old",
			Digests: []string{"sha256:aaa"}, Networks: []string{"bridge"},
			Labels: map[string]string{"drydock.monitor-only": "false"},
			Status: "running", Health: "healthy", Running: true,
			Managed: true, Rollback: true, StopTimeout: 30, HealthTimeout: 120,
		}},
		history: []state.Entry{{
			Time: now.Add(-time.Hour), Container: "web", Image: "app:latest",
			Status: state.StatusUpdated, OldImageID: "sha256:old", NewImageID: "sha256:new",
			Snapshot: &model.Snapshot{ImageID: "sha256:old"},
		}},
		pending: []state.Pending{{Container: "web", Image: "app:latest", Reason: state.PendingReasonApproval, DetectedAt: now}},
		job:     engine.Job{ID: "job-1", Kind: engine.JobUpdate, Status: engine.JobSucceeded},
		jobOK:   true,
	}
}

func testServer(t *testing.T, password string) (*Server, *fakeService) {
	t.Helper()
	cfg := config.Default()
	cfg.API.UI = config.UIConfig{Enabled: true, Username: "admin", Password: password}
	svc := fixture()
	return New(svc, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))), svc
}

func sessionFor(s *Server, csrf string) *http.Cookie {
	return &http.Cookie{
		Name:  sessionCookie,
		Value: s.encodeSession(&session{User: "admin", CSRF: csrf, Exp: time.Now().Add(time.Hour).Unix()}),
	}
}

func TestDashboardRenders(t *testing.T) {
	s, _ := testServer(t, "secret")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionFor(s, "csrf-token"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Dashboard", "web", "Pending updates", "Recent activity", "Rollback", "table responsive", `data-label="Container"`, "Approve &amp; update"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Errorf("CSP = %q", got)
	}
}

func TestReadOnlyModeDisablesActions(t *testing.T) {
	s, svc := testServer(t, "")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), "Read-only dashboard") {
		t.Error("expected the read-only banner")
	}

	form := url.Values{"container": {"web"}, "next": {"/"}}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/update", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=") {
		t.Errorf("location = %q, want an error flash", loc)
	}
	if svc.startCalls != 0 {
		t.Error("read-only mode must not start jobs")
	}
}

func TestLoginFlow(t *testing.T) {
	s, _ := testServer(t, "secret")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Fatalf("expected redirect to login, got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp, err = client.PostForm(ts.URL+"/login", url.Values{"username": {"admin"}, "password": {"wrong"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad password status = %d", resp.StatusCode)
	}

	resp, err = client.PostForm(ts.URL+"/login", url.Values{
		"username": {"admin"}, "password": {"secret"}, "next": {"/containers"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/containers" {
		t.Fatalf("login status = %d location = %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var sc *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "drydock_ui" {
			sc = c
		}
	}
	if sc == nil || sc.Value == "" {
		t.Fatal("session cookie not set")
	}
	if !sc.HttpOnly || sc.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie flags = %+v", sc)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/", nil)
	req.AddCookie(sc)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated dashboard = %d", resp.StatusCode)
	}
}

func TestActionRequiresCSRF(t *testing.T) {
	s, svc := testServer(t, "secret")
	form := url.Values{"container": {"web"}, "next": {"/containers"}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/update", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "right-token"))
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d", rec.Code)
	}
	if svc.startCalls != 0 {
		t.Error("request without CSRF must not start a job")
	}

	form.Set("csrf", "right-token")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/actions/update", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "right-token"))
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/containers?job=job-1" {
		t.Errorf("location = %q", loc)
	}
	if svc.startCalls != 1 || svc.startKind != engine.JobUpdate {
		t.Fatalf("start calls = %d kind = %s", svc.startCalls, svc.startKind)
	}
	if len(svc.startOpts.Only) != 1 || svc.startOpts.Only[0] != "web" {
		t.Errorf("options = %+v", svc.startOpts)
	}
	if svc.startOpts.Force {
		t.Error("a plain update must not force approval")
	}
}

func TestApproveActionForcesUpdate(t *testing.T) {
	s, svc := testServer(t, "secret")
	form := url.Values{"csrf": {"t"}, "container": {"web"}, "next": {"/"}, "approve": {"1"}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/update", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "t"))
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if svc.startCalls != 1 || svc.startKind != engine.JobUpdate {
		t.Fatalf("start calls = %d kind = %s", svc.startCalls, svc.startKind)
	}
	if !svc.startOpts.Force {
		t.Errorf("approve action did not set Force: %+v", svc.startOpts)
	}
	if len(svc.startOpts.Only) != 1 || svc.startOpts.Only[0] != "web" {
		t.Errorf("options = %+v", svc.startOpts)
	}
}

func TestActionBusyShowsError(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.startErr = engine.ErrJobBusy

	form := url.Values{"csrf": {"t"}, "container": {"web"}, "next": {"/"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/update", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "t"))
	s.Handler().ServeHTTP(rec, req)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "error=") {
		t.Errorf("location = %q", loc)
	}
}

func TestRollbackAction(t *testing.T) {
	s, svc := testServer(t, "secret")
	form := url.Values{"csrf": {"t"}, "container": {"web"}, "next": {"/"}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/rollback", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "t"))
	s.Handler().ServeHTTP(rec, req)
	if svc.startKind != engine.JobRollback || svc.startContainer != "web" {
		t.Fatalf("kind = %s container = %q", svc.startKind, svc.startContainer)
	}
}

func TestContainerDetail(t *testing.T) {
	s, _ := testServer(t, "secret")
	req := httptest.NewRequest(http.MethodGet, "/containers/view?name=web", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, want := range []string{"Policy", "sha256:aaa", "Automatic rollback", "drydock.monitor-only", "bridge"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("detail missing %q", want)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "/containers/view?name=missing", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing container status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Not found") {
		t.Errorf("missing container error page: %s", rec.Body.String())
	}
}

func TestApprovalActionOnlyWhenPending(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.containers[0].Approve = true
	svc.pending = nil

	get := func(path string) string {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		return rec.Body.String()
	}

	for _, path := range []string{"/containers", "/containers/view?name=web"} {
		body := get(path)
		if strings.Contains(body, "Approve &amp; update") {
			t.Errorf("%s offers approval while nothing is pending", path)
		}
		if !strings.Contains(body, ">Update") {
			t.Errorf("%s is missing the update action", path)
		}
	}

	svc.pending = []state.Pending{{Container: "web", Image: "app:latest"}}
	for _, path := range []string{"/containers", "/containers/view?name=web"} {
		body := get(path)
		if !strings.Contains(body, "Approve &amp; update") {
			t.Errorf("%s does not offer approval for a pending update", path)
		}
		if !strings.Contains(body, `name="approve"`) {
			t.Errorf("%s does not submit the approve flag", path)
		}
	}
}

func TestCheckActionReturnsToCurrentPage(t *testing.T) {
	s, svc := testServer(t, "secret")
	form := url.Values{"csrf": {"t"}, "next": {"/containers?q=web"}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/check", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "t"))
	s.Handler().ServeHTTP(rec, req)

	if svc.startKind != engine.JobCheck {
		t.Fatalf("kind = %s", svc.startKind)
	}
	if loc := rec.Header().Get("Location"); loc != "/containers?job=job-1&q=web" {
		t.Errorf("location = %q", loc)
	}
}

func TestActionReplacesStaleJobParam(t *testing.T) {
	s, _ := testServer(t, "secret")
	form := url.Values{"csrf": {"t"}, "container": {"web"}, "next": {"/?job=old&q=web"}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/actions/update", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s, "t"))
	s.Handler().ServeHTTP(rec, req)

	if loc := rec.Header().Get("Location"); loc != "/?job=job-1&q=web" {
		t.Errorf("location = %q", loc)
	}
}

func TestUnavailableUpdateActionsAreExplained(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.containers[0].Managed = false

	for _, path := range []string{"/containers", "/containers/view?name=web"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		// The top bar owns one update form; a per-container form would add another.
		if got := strings.Count(body, `action="/actions/update"`); got != 1 {
			t.Errorf("%s offers an update for an unmanaged container", path)
		}
		if !strings.Contains(body, "unmanaged") {
			t.Errorf("%s does not explain why updates are unavailable", path)
		}
	}

	svc.containers[0].Managed = true
	svc.containers[0].MonitorOnly = true
	req := httptest.NewRequest(http.MethodGet, "/containers", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()
	if got := strings.Count(body, `action="/actions/update"`); got != 1 {
		t.Error("containers page offers an update for a monitor-only container")
	}
	if !strings.Contains(body, "monitor only") {
		t.Error("containers page does not explain the monitor-only policy")
	}
}

func TestNonActionablePendingHidesApprove(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.pending = []state.Pending{{Container: "web", Image: "app:latest", Reason: state.PendingReasonMonitorOnly}}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, `name="approve"`) {
		t.Error("monitor-only pending entry offers an approve action")
	}
	if !strings.Contains(body, "Monitor only") {
		t.Error("monitor-only pending entry is not labelled")
	}

	svc.pending[0].Reason = state.PendingReasonDryRun
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionFor(s, "t"))
	s.Handler().ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Dry run") {
		t.Error("dry-run pending entry is not labelled")
	}
}

func TestHistoryFiltering(t *testing.T) {
	s, _ := testServer(t, "secret")
	req := httptest.NewRequest(http.MethodGet, "/history?status=updated", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "web") {
		t.Fatalf("status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/history?status=failed", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "app:latest") {
		t.Error("failed filter should not show the updated entry")
	}
}

func TestStaticAssets(t *testing.T) {
	s, _ := testServer(t, "secret")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/app.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Cache-Control"), "max-age") {
		t.Errorf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(rec.Body.String(), "--accent") {
		t.Error("stylesheet content missing")
	}
}

func TestJobEndpointAuth(t *testing.T) {
	s, _ := testServer(t, "secret")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/jobs/job-1", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous job poll = %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/jobs/job-1", nil)
	req.AddCookie(sessionFor(s, "t"))
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "job-1") {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestSafeNext(t *testing.T) {
	cases := map[string]string{
		"/containers":       "/containers",
		"/history?x=1":      "/history?x=1",
		"":                  "/",
		"//evil.example":    "/",
		"https://evil.test": "/",
		"/\\evil":           "/",
		"containers":        "/",
	}
	for in, want := range cases {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpenRedirectRejected(t *testing.T) {
	s, _ := testServer(t, "secret")
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := client.PostForm(ts.URL+"/login", url.Values{
		"username": {"admin"}, "password": {"secret"}, "next": {"//evil.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Fatalf("open redirect not blocked: %q", loc)
	}
}

func TestHeldUpdateOffersRetry(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.pending[0].Reason = state.PendingReasonHeld
	for _, page := range []string{"/", "/containers", "/containers/view?name=web"} {
		req := httptest.NewRequest(http.MethodGet, page, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		if !strings.Contains(body, "Retry update") || !strings.Contains(body, `name="approve"`) {
			t.Errorf("%s does not offer to retry a held update", page)
		}
	}
}

func TestWaitingUpdateOffersUpdateNow(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.pending[0].Reason = state.PendingReasonMinAge
	for _, page := range []string{"/", "/containers/view?name=web"} {
		req := httptest.NewRequest(http.MethodGet, page, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		if !strings.Contains(body, "Update now") || !strings.Contains(body, `name="approve"`) {
			t.Errorf("%s does not offer to skip the wait", page)
		}
	}
}

func TestPendingShowsTheTargetTag(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.pending[0].NewImage = "app:1.2.4"
	svc.containers[0].Semver = "patch"
	for page, want := range map[string]string{"/": "→ app:1.2.4", "/containers/view?name=web": "follows newer <strong>patch</strong> releases"} {
		req := httptest.NewRequest(http.MethodGet, page, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s lacks %q", page, want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		6 * time.Hour:                 "6 hours",
		2 * time.Minute:               "2 minutes",
		time.Second:                   "1 second",
		36 * time.Hour:                "1 day 12 hours",
		7 * 24 * time.Hour:            "7 days",
		24*time.Hour + 30*time.Second: "1 day",
		90 * time.Minute:              "1 hour 30 minutes",
		0:                             "0 seconds",
		300 * time.Millisecond:        "under a second",
		26*time.Hour + 5*time.Minute + 9*time.Second: "1 day 2 hours",
	} {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestStatusAndReasonLabels(t *testing.T) {
	for in, want := range map[string]string{"rolled_back": "Rolled back", "up_to_date": "Up to date", "updated": "Updated", "something_new": "Something new", "": ""} {
		if got := statusLabel(in); got != want {
			t.Errorf("statusLabel(%q) = %q", in, got)
		}
	}
	for _, reason := range []string{state.PendingReasonHeld, state.PendingReasonDependency, state.PendingReasonMinAge, state.PendingReasonWindow, state.PendingReasonApproval, state.PendingReasonMonitorOnly, state.PendingReasonDryRun, state.PendingReasonCheck} {
		if label := reasonLabel(reason); label == "" || strings.Contains(label, "-") {
			t.Errorf("reasonLabel(%q) = %q", reason, label)
		}
	}
}

func TestNoRawValuesOnPages(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.history = append(svc.history, state.Entry{Time: time.Now(), Container: "web", Status: state.StatusRolledBack})
	svc.containers[0].MinAge = 86400
	for _, page := range []string{"/", "/history", "/containers/view?name=web", "/settings"} {
		req := httptest.NewRequest(http.MethodGet, page, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		for _, raw := range []string{">rolled_back<", ">updated<", "h0m0s", "0s</dd>", "Stop signal</dt><dd class=\"mono\"></dd>"} {
			if strings.Contains(body, raw) {
				t.Errorf("%s shows %q", page, raw)
			}
		}
	}
}

func TestFaviconIsServed(t *testing.T) {
	s, _ := testServer(t, "")
	for path, kind := range map[string]string{"/static/logo.svg": "image/svg+xml", "/static/apple-touch-icon.png": "image/png"} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), kind) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

func TestHintsDoNotRepeatTheBadge(t *testing.T) {
	row := containerRow{Approve: true, MonitorOnly: true, PendingReason: state.PendingReasonApproval, Window: "Sun 03:00-04:00"}
	if got := policyHints(row); strings.Join(got, "|") != "monitor only|window Sun 03:00-04:00" {
		t.Errorf("hints = %q", got)
	}
}

func TestContainerTableHasNoImageColumn(t *testing.T) {
	s, _ := testServer(t, "secret")
	for _, page := range []string{"/", "/containers"} {
		req := httptest.NewRequest(http.MethodGet, page, nil)
		req.AddCookie(sessionFor(s, "t"))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		if strings.Contains(body, `<th scope="col">Image</th>`) || strings.Contains(body, `data-label="Image"`) {
			t.Errorf("%s still has an image column", page)
		}
		// The image stays one hover away, on the container's name.
		if !strings.Contains(body, `href="/containers/view?name=web" title="app:latest"`) {
			t.Errorf("%s does not show the image on the name", page)
		}
	}
}

func get(t *testing.T, s *Server, path string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(sessionFor(s, "t"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec.Body.String()
}

func TestClearLastChange(t *testing.T) {
	for _, tt := range []struct {
		name, container string
		want            []string
	}{{"one", "web", []string{"web"}}, {"all", "", nil}} {
		t.Run(tt.name, func(t *testing.T) {
			s, svc := testServer(t, "secret")
			if body := get(t, s, "/containers"); !strings.Contains(body, `aria-label="Clear the last change of web"`) || !strings.Contains(body, "Clear all") {
				t.Fatal("clear buttons missing")
			}
			form := url.Values{"csrf": {"t"}, "container": {tt.container}, "next": {"/containers?q=web"}}
			req := httptest.NewRequest(http.MethodPost, "/actions/clear", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.AddCookie(sessionFor(s, "t"))
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/containers?q=web" {
				t.Fatalf("status = %d, location = %q", rec.Code, rec.Header().Get("Location"))
			}
			if len(svc.clearCalls) != 1 || !slices.Equal(svc.clearCalls[0], tt.want) {
				t.Fatalf("calls = %q", svc.clearCalls)
			}
			body := get(t, s, "/containers")
			if strings.Contains(body, "Clear all") || strings.Contains(body, `aria-label="Clear the last change`) {
				t.Error("a cleared last change is still shown")
			}
			if svc.startCalls != 0 {
				t.Error("clearing must not start a job")
			}
		})
	}
}

func TestClearLastChangeNeedsLoginAndCSRF(t *testing.T) {
	s, svc := testServer(t, "")
	if strings.Contains(get(t, s, "/containers"), "Clear all") {
		t.Error("a read-only dashboard must not offer Clear")
	}
	form := url.Values{"csrf": {"t"}, "container": {"web"}, "next": {"/"}}
	req := httptest.NewRequest(http.MethodPost, "/actions/clear", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.Handler().ServeHTTP(httptest.NewRecorder(), req)

	s2, svc2 := testServer(t, "secret")
	form.Set("csrf", "wrong")
	req = httptest.NewRequest(http.MethodPost, "/actions/clear", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionFor(s2, "t"))
	rec := httptest.NewRecorder()
	s2.Handler().ServeHTTP(rec, req)
	if len(svc.clearCalls)+len(svc2.clearCalls) != 0 || rec.Code != http.StatusForbidden {
		t.Errorf("cleared without a login or a valid token: %v %v, status %d", svc.clearCalls, svc2.clearCalls, rec.Code)
	}
}

func TestLastChangeFor(t *testing.T) {
	s, svc := testServer(t, "secret")
	svc.history = append(svc.history, state.Entry{Time: time.Now().Add(-10 * 24 * time.Hour), Container: "db", Status: state.StatusFailed})
	svc.containers = append(svc.containers, engine.ContainerView{Name: "db", Image: "db:1", Managed: true, Running: true, Status: "running", Health: "none"})
	s.cfg.API.UI.LastChangeFor = config.Duration{Duration: 7 * 24 * time.Hour}
	rows := s.rows(svc.containers, svc.history, nil)
	got := map[string]bool{}
	for _, r := range rows {
		got[r.Name] = !r.LastTime.IsZero()
	}
	if !got["web"] || got["db"] {
		t.Errorf("shown = %v, want web only", got)
	}
	s.cfg.API.UI.LastChangeFor = config.Duration{}
	for _, r := range s.rows(svc.containers, svc.history, nil) {
		if r.LastTime.IsZero() {
			t.Errorf("%s: hidden without a limit", r.Name)
		}
	}
}

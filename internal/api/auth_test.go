package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/engine"
	"github.com/sasho132/drydock/internal/model"
	"github.com/sasho132/drydock/internal/notify"
	"github.com/sasho132/drydock/internal/state"
)

var (
	readRoutes   = []string{"/v1/version", "/v1/containers", "/v1/history", "/v1/pending", "/v1/jobs", "/v1/jobs/job-1"}
	changeRoutes = []string{"/v1/check", "/v1/update", "/v1/rollback", "/v1/jobs"}
)

func authServer(t *testing.T, svc Service, token, password string) string {
	t.Helper()
	cfg := config.Default()
	cfg.API.Token = token
	cfg.API.UI.Password = password
	srv := httptest.NewServer(New(svc, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))).Handler())
	t.Cleanup(srv.Close)
	return srv.URL
}

func status(t *testing.T, method, url, token string) int {
	t.Helper()
	resp, err := send(method, url, token, `{"container":"web"}`)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestRouteAccess(t *testing.T) {
	tests := []struct {
		name, token, password, sent string
		read, change                int // 0 means any success
	}{
		{"nothing configured", "", "", "", 0, 403},
		{"nothing configured, token sent", "", "", "x", 0, 403},
		{"nothing configured, empty token sent", "", "", " ", 0, 403},
		{"password only", "", "pw", "", 401, 403},
		{"token only, none sent", "tok", "", "", 401, 401},
		{"token only, wrong", "tok", "", "tokk", 401, 401},
		{"token only, right", "tok", "", "tok", 0, 0},
		{"both, none sent", "tok", "pw", "", 401, 401},
		{"both, password as token", "tok", "pw", "pw", 401, 401},
		{"both, right", "tok", "pw", "tok", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeService{}
			base := authServer(t, svc, tt.token, tt.password)
			check := func(method, route string, want int) {
				t.Helper()
				got := status(t, method, base+route, tt.sent)
				if (want == 0 && got >= 300) || (want != 0 && got != want) {
					t.Errorf("%s %s = %d, want %d (0 = success)", method, route, got, want)
				}
			}
			for _, r := range readRoutes {
				check(http.MethodGet, r, tt.read)
			}
			for _, r := range changeRoutes {
				check(http.MethodPost, r, tt.change)
			}
			if tt.change != 0 && (svc.runCalls != 0 || svc.rollbackTo != "" || svc.lastJobKind != "") {
				t.Error("a refused request reached the engine")
			}
			for _, r := range []string{"/healthz", "/readyz", "/metrics"} {
				check(http.MethodGet, r, 0)
			}
		})
	}
}

type historyService struct{ fakeService }

func (historyService) History(int) []state.Entry {
	return []state.Entry{{Container: "db", Status: state.StatusUpdated, Snapshot: &model.Snapshot{
		Config: &container.Config{Env: []string{"POSTGRES_PASSWORD=hunter2"}},
	}}}
}

func TestHistoryOmitsSnapshots(t *testing.T) {
	base := authServer(t, &historyService{}, "tok", "")
	resp, err := send(http.MethodGet, base+"/v1/history", "tok", "")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if body := string(b); !strings.Contains(body, `"db"`) || strings.Contains(body, "hunter2") || strings.Contains(body, "snapshot") {
		t.Errorf("body = %s", body)
	}
}

func TestDashboardSessionMayReadButNotChange(t *testing.T) {
	cfg := config.Default()
	cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	cfg.API.UI.Username, cfg.API.UI.Password = "admin", "pw"
	cfg.API.Token = "tok"
	store, err := state.Open(cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng := engine.New(cfg, nil, nil, store, notify.New(nil, log), nil, log)
	srv := httptest.NewServer(New(eng, cfg, log).Handler())
	defer srv.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func() int {
		resp, err := client.Get(srv.URL + "/v1/history")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := get(); got != http.StatusUnauthorized {
		t.Fatalf("read before login = %d", got)
	}
	resp, err := client.PostForm(srv.URL+"/login", url.Values{"username": {"admin"}, "password": {"pw"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := get(); got != http.StatusOK {
		t.Errorf("read after login = %d", got)
	}
	resp, err = client.Post(srv.URL+"/v1/update", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("change with a session = %d, want 401", resp.StatusCode)
	}
}

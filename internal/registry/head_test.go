package registry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/config"
)

// counting serves one multi-arch tag and counts requests by method. head
// decides how HEAD is answered.
type counting struct {
	mu    sync.Mutex
	calls map[string]int
	head  func(w http.ResponseWriter)
}

func (c *counting) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.calls[r.Method]++
	c.mu.Unlock()
	if r.Method == http.MethodHead {
		c.head(w)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
	w.Header().Set("Docker-Content-Digest", "sha256:index")
	json.NewEncoder(w).Encode(map[string]any{"manifests": []map[string]any{
		{"digest": "sha256:amd64", "platform": map[string]string{"os": "linux", "architecture": "amd64"}},
	}})
}

func headWithDigest(d string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { w.Header().Set("Docker-Content-Digest", d) }
}

func TestResolveAsksForTheDigestFirst(t *testing.T) {
	amd64 := Platform{OS: "linux", Arch: "amd64"}
	tests := []struct {
		name        string
		head        func(http.ResponseWriter)
		known       []string
		heads, gets int
		platform    string
	}{
		{"unchanged: HEAD only", headWithDigest("sha256:index"), []string{"sha256:other", "sha256:index"}, 1, 0, "sha256:index"},
		{"changed: HEAD, then GET", headWithDigest("sha256:index"), []string{"sha256:old"}, 1, 1, "sha256:amd64"},
		{"nothing known: GET only", headWithDigest("sha256:index"), nil, 0, 1, "sha256:amd64"},
		{"HEAD without a digest", func(http.ResponseWriter) {}, []string{"sha256:index"}, 1, 1, "sha256:amd64"},
		{"HEAD not allowed", func(w http.ResponseWriter) { w.WriteHeader(http.StatusMethodNotAllowed) }, []string{"sha256:index"}, 1, 1, "sha256:amd64"},
		// A local platform digest still matches after the GET, as before.
		{"known platform digest", headWithDigest("sha256:index"), []string{"sha256:amd64"}, 1, 1, "sha256:amd64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &counting{calls: map[string]int{}, head: tt.head}
			srv := httptest.NewServer(h)
			defer srv.Close()
			ref := strings.TrimPrefix(srv.URL, "http://") + "/app:1.0"
			res, err := newTestClient(nil).Resolve(context.Background(), ref, amd64, tt.known...)
			if err != nil {
				t.Fatal(err)
			}
			if h.calls[http.MethodHead] != tt.heads || h.calls[http.MethodGet] != tt.gets {
				t.Errorf("HEAD %d, GET %d; want %d, %d", h.calls[http.MethodHead], h.calls[http.MethodGet], tt.heads, tt.gets)
			}
			if res.Digest != "sha256:index" || res.PlatformDigest != tt.platform {
				t.Errorf("result %+v", res)
			}
		})
	}
}

func TestResolveDoesNotRetryARealHeadFailure(t *testing.T) {
	h := &counting{calls: map[string]int{}, head: func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ref := strings.TrimPrefix(srv.URL, "http://") + "/app:1.0"
	if _, err := newTestClient(nil).Resolve(context.Background(), ref, Platform{}, "sha256:index"); err == nil {
		t.Fatal("a missing tag must be an error")
	}
	if h.calls[http.MethodGet] != 0 {
		t.Error("a 404 to HEAD was followed by a GET")
	}
}

func TestRateLimitIsNamed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	ref := strings.TrimPrefix(srv.URL, "http://") + "/app:1.0"
	c := New(config.RegistryConfig{Retries: 1, Timeout: config.Duration{Duration: 5 * time.Second}, PlainHTTP: true}, nil)
	_, err := c.Resolve(context.Background(), ref, Platform{})
	if err == nil || !strings.Contains(err.Error(), "limiting requests from this address (429 Too Many Requests") ||
		!strings.Contains(err.Error(), "registry.auths") {
		t.Errorf("err = %v", err)
	}
}

func TestDockerHubRefusalIsExplained(t *testing.T) {
	msg := anonymousDenied(dockerHubAPI, "henrygd/beszel-agent").Error()
	for _, want := range []string{"Docker Hub refused anonymous access to henrygd/beszel-agent", "limiting anonymous requests", "Docker Hub account"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}

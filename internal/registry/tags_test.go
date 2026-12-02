package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestTagsFollowsPagination(t *testing.T) {
	var srvURL string
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") != "repository:team/app:pull" {
			t.Errorf("scope = %q", r.URL.Query().Get("scope"))
		}
		json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
	})
	mux.HandleFunc("/v2/team/app/tags/list", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="test"`, srvURL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Query().Get("last") {
		case "":
			w.Header().Set("Link", `</v2/team/app/tags/list?last=1.1&n=1000>; rel="next"`)
			json.NewEncoder(w).Encode(map[string]any{"tags": []string{"1.0", "1.1"}})
		case "1.1":
			json.NewEncoder(w).Encode(map[string]any{"tags": []string{"1.2", "latest"}})
		}
	})
	ref := strings.TrimPrefix(srv.URL, "http://") + "/team/app:1.0"
	tags, err := newTestClient(nil).Tags(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1.0", "1.1", "1.2", "latest"}; !slices.Equal(tags, want) {
		t.Errorf("tags = %v", tags)
	}
}

func TestTagsRefusesForeignOrEndlessLinks(t *testing.T) {
	for name, link := range map[string]string{
		"other host": `<https://evil.example/v2/app/tags/list?last=x>; rel="next"`,
		"endless":    `</v2/app/tags/list?last=x>; rel="next"`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Link", link)
			json.NewEncoder(w).Encode(map[string]any{"tags": []string{"1.0"}})
		}))
		_, err := newTestClient(nil).Tags(context.Background(), strings.TrimPrefix(srv.URL, "http://")+"/app:1.0")
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		srv.Close()
	}
}

func TestResolveReportsMissingPlatform(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		json.NewEncoder(w).Encode(map[string]any{"manifests": []map[string]any{
			{"digest": "sha256:amd64", "platform": map[string]string{"os": "linux", "architecture": "amd64"}},
		}})
	}))
	defer srv.Close()
	ref := strings.TrimPrefix(srv.URL, "http://") + "/app:2.0"
	for p, want := range map[Platform]bool{{OS: "linux", Arch: "arm64"}: true, {OS: "linux", Arch: "amd64"}: false, {}: false} {
		res, err := newTestClient(nil).Resolve(context.Background(), ref, p)
		if err != nil || res.MissingPlatform != want {
			t.Errorf("%+v: missing = %v, err = %v", p, res.MissingPlatform, err)
		}
	}
}

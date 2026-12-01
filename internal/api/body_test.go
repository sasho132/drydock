package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChunkedBodyIsHonoured(t *testing.T) {
	svc := &fakeService{}
	srv := httptest.NewServer(newTestServer(svc, "tok").Handler())
	defer srv.Close()
	post := func(path, body string) int {
		t.Helper()
		// Hiding the reader's type makes the client send it chunked.
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, io.MultiReader(strings.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if got := post("/v1/update", `{"dry_run":true,"containers":["web"]}`); got != http.StatusOK {
		t.Fatalf("update = %d", got)
	}
	if !svc.lastRun.DryRun || len(svc.lastRun.Only) != 1 {
		t.Errorf("chunked body ignored: %+v", svc.lastRun)
	}
	if got := post("/v1/jobs", `{"kind":"check"}`); got != http.StatusAccepted || svc.lastJobKind != "check" {
		t.Errorf("jobs = %d, kind = %q", got, svc.lastJobKind)
	}
	calls := svc.runCalls
	for _, body := range []string{"{", `{"dry_run":`, "nope"} {
		if got := post("/v1/update", body); got != http.StatusBadRequest {
			t.Errorf("body %q = %d, want 400", body, got)
		}
	}
	if svc.runCalls != calls {
		t.Error("a malformed body started a run")
	}
	if got := post("/v1/update", ""); got != http.StatusOK {
		t.Errorf("empty body = %d", got)
	}
}

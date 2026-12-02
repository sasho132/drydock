package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sasho132/drydock/internal/config"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type received struct {
	header http.Header
	body   map[string]any
}

// endpoint records every request and answers with status.
func endpoint(t *testing.T, status int) (url string, got *[]received) {
	t.Helper()
	got = &[]received{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := received{header: r.Header}
		if err := json.NewDecoder(r.Body).Decode(&rec.body); err != nil {
			t.Errorf("payload is not JSON: %v", err)
		}
		*got = append(*got, rec)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, got
}

func report() Report {
	return Report{Duration: "1s", Updated: 1, Failed: 1, RolledBack: 1, Pending: 2, Results: []Result{
		{Container: "web", Image: "app:latest", Status: "updated"},
		{Container: "db", Image: "db:latest", Status: "failed", Message: "no space left"},
	}}
}

func TestWebhookPayload(t *testing.T) {
	for _, typ := range []string{"webhook", "json"} {
		url, got := endpoint(t, 204)
		d := New([]config.Notification{{Type: typ, URL: url, Headers: map[string]string{"Authorization": "Bearer x"}}}, quiet)
		d.Send(context.Background(), report())
		if len(*got) != 1 {
			t.Fatalf("%s: %d requests", typ, len(*got))
		}
		r := (*got)[0]
		if r.header.Get("Authorization") != "Bearer x" || r.header.Get("Content-Type") != "application/json" {
			t.Errorf("%s: headers = %v", typ, r.header)
		}
		if r.body["updated"] != 1.0 || len(r.body["results"].([]any)) != 2 {
			t.Errorf("%s: body = %v", typ, r.body)
		}
	}
}

func TestSlackPayload(t *testing.T) {
	url, got := endpoint(t, 200)
	New([]config.Notification{{Type: "slack", URL: url}}, quiet).Send(context.Background(), report())
	if len(*got) != 1 {
		t.Fatalf("%d requests", len(*got))
	}
	text, _ := (*got)[0].body["text"].(string)
	for _, want := range []string{"1 updated, 1 failed, 1 rolled back, 2 pending", "db (db:latest): failed - no space left"} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q lacks %q", text, want)
		}
	}
	if blocks, _ := (*got)[0].body["blocks"].([]any); len(blocks) != 2 {
		t.Errorf("blocks = %v", blocks)
	}
}

func TestSummaryMentionsDryRun(t *testing.T) {
	if got := (Report{DryRun: true}).Summary(); got != "drydock: 0 updated, 0 failed, dry run" {
		t.Errorf("summary = %q", got)
	}
}

func TestEventsFilterDeliveries(t *testing.T) {
	tests := []struct {
		events []string
		report Report
		want   bool
	}{
		{nil, Report{}, true},
		{[]string{"update"}, Report{Updated: 1}, true},
		{[]string{"Updated"}, Report{Updated: 1}, true},
		{[]string{"update"}, Report{Failed: 1}, false},
		{[]string{"failure"}, Report{Failed: 1}, true},
		{[]string{"failure"}, Report{Updated: 1}, false},
		{[]string{"success"}, Report{}, true},
		{[]string{"success"}, Report{Failed: 1}, false},
		{[]string{"rollback"}, Report{RolledBack: 1}, true},
		{[]string{"rollback"}, Report{Failed: 1}, false},
		{[]string{"failure"}, Report{RolledBack: 1}, true},
		{[]string{"failure"}, Report{RolledBack: 1, Manual: true}, false},
		{[]string{"failure"}, Report{Failed: 1, Manual: true}, true},
		{[]string{"rollback"}, Report{RolledBack: 1, Manual: true}, true},
		{[]string{"success"}, Report{Updated: 1, RolledBack: 1}, false},
		{[]string{"rolled_back"}, Report{}, false},
		{[]string{"error"}, Report{Failed: 1}, true},
		{[]string{" failure "}, Report{Failed: 1}, true},
		{[]string{" Success\t"}, Report{}, true},
		{[]string{"update", "rollback"}, Report{RolledBack: 1}, true},
		{[]string{"nonsense"}, Report{Updated: 1, Failed: 1}, false},
	}
	for _, tt := range tests {
		url, got := endpoint(t, 200)
		New([]config.Notification{{Type: "json", URL: url, Events: tt.events}}, quiet).Send(context.Background(), tt.report)
		if (len(*got) == 1) != tt.want {
			t.Errorf("events %v, report %+v: sent = %v, want %v", tt.events, tt.report, len(*got) == 1, tt.want)
		}
	}
}

func TestFailuresAreReportedAndDoNotStopOthers(t *testing.T) {
	bad, _ := endpoint(t, 500)
	good, got := endpoint(t, 200)
	d := New([]config.Notification{
		{Type: "json", URL: bad},
		{Type: "json", URL: "http://127.0.0.1:1/unreachable"},
		{Type: "json", URL: "://invalid"},
		{Type: "json", URL: good},
		{Type: "json", URL: good, Events: []string{"rollback"}}, // filtered: no result
	}, quiet)
	var results []string
	d.OnResult = func(r string) { results = append(results, r) }
	d.Send(context.Background(), Report{Updated: 1})
	if want := []string{ResultFailed, ResultFailed, ResultFailed, ResultSent}; !slices.Equal(results, want) {
		t.Errorf("results = %v, want %v", results, want)
	}
	if len(*got) != 1 {
		t.Errorf("good endpoint got %d requests", len(*got))
	}
}

func TestDisabled(t *testing.T) {
	var none *Dispatcher
	none.Send(context.Background(), report()) // must not panic
	if none.Enabled() || New(nil, quiet).Enabled() || New([]config.Notification{{Type: "pigeon"}}, quiet).Enabled() {
		t.Error("dispatcher without usable sinks must be disabled")
	}
}

func TestTextFitsSlackAndKeepsFailures(t *testing.T) {
	r := Report{Duration: "1s", Failed: 1, RolledBack: 1}
	for range 200 {
		r.Results = append(r.Results, Result{Container: "up-to-date", Image: "registry.example.com/team/app:latest", Status: "up_to_date"})
	}
	r.Results = append(r.Results,
		Result{Container: "undone", Image: "app", Status: "rolled_back"},
		Result{Container: "broken", Image: "app", Status: "failed", Message: strings.Repeat("é", 5000)})
	text := r.Text()
	if len(text) > slackLimit || !utf8.ValidString(text) {
		t.Fatalf("length = %d, valid = %v", len(text), utf8.ValidString(text))
	}
	broken, undone, ok := strings.Index(text, "broken"), strings.Index(text, "undone"), strings.Index(text, "up-to-date")
	if broken < 0 || broken > undone || undone > ok {
		t.Errorf("failures must come first: %s", text)
	}
	// Every container is either listed or counted.
	listed := strings.Count(text, "\n  - ")
	if want := fmt.Sprintf("\n  ... and %d more", len(r.Results)-listed); !strings.HasSuffix(text, want) {
		t.Errorf("text ends %q, want %q", text[len(text)-40:], want)
	}
	if r.Results[0].Container != "up-to-date" {
		t.Error("Text must not reorder the report")
	}
}

func TestTextIsCompleteWhenItFits(t *testing.T) {
	// Every size up to and past the limit: never too long, never a needless cut.
	for n := range 120 {
		r := Report{Duration: "1s"}
		for range n {
			r.Results = append(r.Results, Result{Container: "web", Image: "app:latest", Status: "up_to_date"})
		}
		text := r.Text()
		full := len(r.Summary()+" in 1s") + n*len("\n  - web (app:latest): up_to_date")
		if len(text) > slackLimit || strings.Contains(text, " more") != (full > slackLimit) {
			t.Fatalf("%d results: length %d, full %d", n, len(text), full)
		}
	}
}

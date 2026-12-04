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
	r := report()
	r.Results = append(r.Results, Result{Container: "<!channel>", Image: "a&b", Status: "failed", Message: "x <@U1> y"})
	New([]config.Notification{{Type: "slack", URL: url}}, quiet).Send(context.Background(), r)
	if len(*got) != 1 {
		t.Fatalf("%d requests", len(*got))
	}
	body := (*got)[0].body
	if body["text"] != "*Drydock* · 1 failed · 1 rolled back · 1 updated · 2 waiting" {
		t.Errorf("text = %q", body["text"])
	}
	att := body["attachments"].([]any)[0].(map[string]any)
	text, _ := att["text"].(string)
	want := "*Failed (2)*\n`db` · `db:latest`\n└ no space left\n`&lt;!channel&gt;` · `a&amp;b`\n└ x &lt;@U1&gt; y\n\n*Updated (1)*\n`web` · `app:latest`"
	if text != want {
		t.Errorf("text =\n%s\nwant\n%s", text, want)
	}
	if att["color"] != "#E5484D" || !strings.HasPrefix(att["footer"].(string), "Drydock ") {
		t.Errorf("attachment = %v", att)
	}
}

func TestSummary(t *testing.T) {
	for r, want := range map[*Report]string{
		{DryRun: true}:                         "Drydock: Everything up to date (dry run)",
		{Updated: 2, Pending: 1}:               "Drydock: 2 updated · 1 waiting",
		{RolledBack: 1, Manual: true}:          "Drydock: 1 rolled back on request",
		{Failed: 1, RolledBack: 2, Updated: 3}: "Drydock: 1 failed · 2 rolled back · 3 updated",
	} {
		if got := r.Summary(); got != want {
			t.Errorf("summary = %q, want %q", got, want)
		}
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

func TestTextFitsAndKeepsFailures(t *testing.T) {
	r := Report{Duration: "1s", Failed: 1, RolledBack: 1, Updated: 200}
	for range 200 {
		r.Results = append(r.Results, Result{Container: "fresh", Image: "registry.example.com/team/app:latest", Status: "updated"})
	}
	r.Results = append(r.Results,
		Result{Container: "undone", Image: "app", Status: "rolled_back"},
		Result{Container: "broken", Image: "app", Status: "failed", Message: strings.Repeat("é", 5000)})
	for _, limit := range []int{ntfyLimit, slackLimit, discordDescriptionLimit} {
		for name, text := range map[string]string{"plain": r.Text(limit), "slack": r.layout(slackStyle, limit), "discord": r.layout(discordStyle, limit)} {
			if len(text) > limit || !utf8.ValidString(text) {
				t.Fatalf("%s/%d: length = %d, valid = %v", name, limit, len(text), utf8.ValidString(text))
			}
			broken, undone, fresh := strings.Index(text, "broken"), strings.Index(text, "undone"), strings.Index(text, "fresh")
			if broken < 0 || broken > undone || undone > fresh {
				t.Errorf("%s/%d: failures must come first: %.300s", name, limit, text)
			}
			// Every container is either listed or counted.
			listed := strings.Count(text, "fresh")
			if want := fmt.Sprintf("… and %d more", 200-listed); !strings.HasSuffix(text, want) {
				t.Errorf("%s/%d: text ends %q, want %q", name, limit, text[len(text)-40:], want)
			}
		}
	}
	if r.Results[0].Container != "fresh" {
		t.Error("Text must not reorder the report")
	}
}

func TestTextIsCompleteWhenItFits(t *testing.T) {
	// Every size up to and past the limit: never too long, never a needless cut.
	item := len(plainStyle.item(Result{Container: "web", Image: "app:latest"})) + 1
	for n := range 120 {
		r := Report{Duration: "1s"}
		for range n {
			r.Results = append(r.Results, Result{Container: "web", Image: "app:latest", Status: "updated"})
		}
		text := r.Text(ntfyLimit)
		full := len("Updated (n)\n") + n*item
		if len(text) > ntfyLimit || strings.Contains(text, " more") != (full > ntfyLimit-moreReserve) {
			t.Fatalf("%d results: length %d, full %d", n, len(text), full)
		}
	}
}

func TestPlainText(t *testing.T) {
	r := Report{UpToDate: 3, Results: []Result{
		{Container: "web", Image: "nginx:1", Status: "pending", Message: "update available (too new: 2h of 24h)"},
		{Container: "db", Image: "postgres:16", Status: "updated", OldImageID: "sha256:aaaaaaaaaaaaaaaa", NewImageID: "sha256:bbbbbbbbbbbbbbbb"},
	}}
	want := "Updated (1)\n  • db · postgres:16\n    aaaaaaaaaaaa → bbbbbbbbbbbb\n\nWaiting (1)\n  • web · nginx:1\n    too new: 2h of 24h\n\nUp to date: 3"
	if got := r.Text(ntfyLimit); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := (Report{}).Text(ntfyLimit); got != "Nothing to report." {
		t.Errorf("empty = %q", got)
	}
}

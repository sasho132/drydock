package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sasho132/drydock/internal/config"
)

func bigReport(n int) Report {
	r := Report{Duration: "1s", Failed: 1}
	r.Results = append(r.Results, Result{Container: "broken", Image: "app", Status: "failed", Message: "boom"})
	for range n {
		r.Results = append(r.Results, Result{Container: "fine", Image: "registry.example.com/app:latest", Status: "up_to_date"})
	}
	return r
}

func TestDiscordPayload(t *testing.T) {
	url, got := endpoint(t, http.StatusNoContent)
	r := bigReport(200)
	r.StartedAt = time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	for i := range 300 {
		r.Results = append(r.Results, Result{Container: fmt.Sprintf("app_%d", i), Image: "registry.example.com/app:latest", Status: "updated",
			OldImageID: "sha256:0123456789abcdef", NewImageID: "sha256:fedcba9876543210"})
	}
	r.Updated, r.UpToDate = 300, 200
	New([]config.Notification{{Type: "discord", URL: url}}, quiet).Send(context.Background(), r)
	if len(*got) != 1 {
		t.Fatalf("%d requests", len(*got))
	}
	body := (*got)[0].body
	content, _ := body["content"].(string)
	if content != "**Drydock** · 1 failed · 300 updated" {
		t.Errorf("content = %q", content)
	}
	embeds, _ := body["embeds"].([]any)
	if len(embeds) != 1 {
		t.Fatalf("embeds = %v", body["embeds"])
	}
	e := embeds[0].(map[string]any)
	desc, _ := e["description"].(string)
	if utf8.RuneCountInString(desc) > discordDescriptionLimit || len(desc) > discordDescriptionLimit {
		t.Errorf("description is %d bytes", len(desc))
	}
	for _, want := range []string{"**Failed (1)**\n`broken` · `app`\n└ boom", "**Updated (300)**", "`0123456789ab → fedcba987654`", "… and ", "more\n\nUp to date: 200"} {
		if !strings.Contains(desc, want) {
			t.Errorf("description lacks %q:\n%s", want, desc)
		}
	}
	if e["color"] != float64(colourFailed) || e["timestamp"] != "2026-12-04T03:00:00Z" {
		t.Errorf("color = %v, timestamp = %v", e["color"], e["timestamp"])
	}
	if m, _ := body["allowed_mentions"].(map[string]any); m == nil || len(m["parse"].([]any)) != 0 {
		t.Errorf("mentions must be disabled: %v", body["allowed_mentions"])
	}
}

func TestDiscordDescription(t *testing.T) {
	r := Report{UpToDate: 3, Pending: 1, Updated: 1, Results: []Result{
		{Container: "web_1", Image: "nginx:1", Status: "pending", Message: "update available (too new: 2h < 24h)"},
		{Container: "db", Image: "postgres:16", Status: "updated"},
		{Container: "x", Image: "y", Status: "up_to_date"},
	}}
	want := "**Updated (1)**\n`db` · `postgres:16`\n\n**Waiting (1)**\n`web_1` · `nginx:1`\n└ too new: 2h < 24h\n\nUp to date: 3"
	if got := r.layout(discordStyle, discordDescriptionLimit); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := (Report{RolledBack: 1, Manual: true, DryRun: true}).colour(); got != colourRolledBack {
		t.Errorf("colour = %x", got)
	}
	if got := discordMarkdown.Replace("a_b *c* `d` > e"); got != `a\_b \*c\* 'd' \> e` {
		t.Errorf("escape = %q", got)
	}
}

func TestNtfyRequest(t *testing.T) {
	type request struct {
		header http.Header
		body   string
	}
	var got []request
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, request{r.Header, string(b)})
	}))
	defer srv.Close()
	d := New([]config.Notification{{Type: "ntfy", URL: srv.URL + "/drydock", Headers: map[string]string{"Authorization": "Bearer tk", "Tags": "ship"}}}, quiet)
	d.Send(context.Background(), bigReport(300))
	d.Send(context.Background(), Report{Duration: "1s", Updated: 1})
	if len(got) != 2 {
		t.Fatalf("%d requests", len(got))
	}
	fail, ok := got[0], got[1]
	if len(fail.body) > ntfyLimit || !strings.HasPrefix(fail.body, "Failed (1)\n  • broken · app\n    boom") {
		t.Errorf("body (%d bytes) = %.60q", len(fail.body), fail.body)
	}
	title, _ := new(mime.WordDecoder).DecodeHeader(fail.header.Get("Title"))
	if title != "Drydock: 1 failed" || fail.header.Get("Priority") != "high" || ok.header.Get("Priority") != "default" {
		t.Errorf("title = %q, priorities = %q, %q", title, fail.header.Get("Priority"), ok.header.Get("Priority"))
	}
	for r, want := range map[*Report]string{{Failed: 1, Updated: 1}: "rotating_light", {RolledBack: 1}: "leftwards_arrow_with_hook", {Updated: 1}: "white_check_mark", {Pending: 1}: "hourglass_flowing_sand", {}: "zzz"} {
		if got := r.ntfyTag(); got != want {
			t.Errorf("%+v: tag = %q, want %q", *r, got, want)
		}
	}
	if fail.header.Get("Authorization") != "Bearer tk" || fail.header.Get("Tags") != "ship" {
		t.Errorf("configured headers must win: %v", fail.header)
	}
}

// smtpMail is what the fake server received.
type smtpMail struct {
	auth, from string
	to         []string
	data       string
	tls        bool
}

// fakeSMTP serves one SMTP session. With implicit it speaks TLS from the start;
// with starttls it offers STARTTLS.
func fakeSMTP(t *testing.T, implicit, starttls bool) (addr string, roots *x509.CertPool, got <-chan smtpMail) {
	t.Helper()
	tlsSrv := httptest.NewTLSServer(http.NotFoundHandler()) // only for its certificate
	t.Cleanup(tlsSrv.Close)
	roots = x509.NewCertPool()
	roots.AddCert(tlsSrv.Certificate())
	tlsConfig := &tls.Config{Certificates: tlsSrv.TLS.Certificates}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	if implicit {
		ln = tls.NewListener(ln, tlsConfig)
	}
	ch := make(chan smtpMail, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		m := smtpMail{tls: implicit}
		defer func() { ch <- m }()
		tp := textproto.NewConn(conn)
		tp.PrintfLine("220 fake ESMTP")
		for {
			line, err := tp.ReadLine()
			if err != nil {
				return
			}
			verb, arg, _ := strings.Cut(line, " ")
			switch strings.ToUpper(verb) {
			case "EHLO":
				if starttls && !m.tls {
					tp.PrintfLine("250-fake")
					tp.PrintfLine("250-STARTTLS")
				} else {
					tp.PrintfLine("250-fake")
				}
				tp.PrintfLine("250 AUTH PLAIN")
			case "STARTTLS":
				tp.PrintfLine("220 go ahead")
				tc := tls.Server(conn, tlsConfig)
				if tc.Handshake() != nil {
					return
				}
				conn, m.tls = tc, true
				tp = textproto.NewConn(tc)
			case "AUTH":
				b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(arg, "PLAIN "))
				m.auth = string(b)
				tp.PrintfLine("235 ok")
			case "MAIL":
				m.from = arg
				tp.PrintfLine("250 ok")
			case "RCPT":
				m.to = append(m.to, arg)
				tp.PrintfLine("250 ok")
			case "DATA":
				tp.PrintfLine("354 go")
				lines, _ := tp.ReadDotLines()
				m.data = strings.Join(lines, "\n")
				tp.PrintfLine("250 queued")
			case "QUIT":
				tp.PrintfLine("221 bye")
				return
			default:
				tp.PrintfLine("502 unknown")
			}
		}
	}()
	return ln.Addr().String(), roots, ch
}

func emailSink(scheme, addr string) config.Notification {
	return config.Notification{
		Type: "email", URL: scheme + "://" + addr,
		From: "Drydock <drydock@example.com>", To: []string{"ops@example.com", "Ann <ann@example.com>"},
	}
}

func sendEmail(t *testing.T, cfg config.Notification, roots *x509.CertPool, r Report) []string {
	t.Helper()
	d := New([]config.Notification{cfg}, quiet)
	d.roots = roots
	var results []string
	d.OnResult = func(s string) { results = append(results, s) }
	d.Send(context.Background(), r)
	return results
}

func TestEmail(t *testing.T) {
	for _, tt := range []struct {
		name               string
		implicit, starttls bool
		scheme             string
	}{
		{"smtps", true, false, "smtps"},
		{"starttls", false, true, "smtp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			addr, roots, got := fakeSMTP(t, tt.implicit, tt.starttls)
			cfg := emailSink(tt.scheme, addr)
			cfg.Username, cfg.Password = "bot", "s3cret"
			r := Report{Duration: "1s", Failed: 1, Results: []Result{{Container: "café", Image: "app", Status: "failed", Message: "boom"}, {Container: "<script>", Image: "x", Status: "updated"}}}
			if res := sendEmail(t, cfg, roots, r); len(res) != 1 || res[0] != ResultSent {
				t.Fatalf("results = %v", res)
			}
			m := <-got
			if !m.tls || m.auth != "\x00bot\x00s3cret" || m.from != "FROM:<drydock@example.com>" || len(m.to) != 2 || m.to[1] != "TO:<ann@example.com>" {
				t.Errorf("session = %+v", m)
			}
			head, body, _ := strings.Cut(m.data, "\n\n")
			if !strings.Contains(head, "Subject: Drydock: 1 failed") || !strings.Contains(head, `To: <ops@example.com>, "Ann" <ann@example.com>`) {
				t.Errorf("headers = %s", head)
			}
			text, html := emailParts(t, head, body)
			if !strings.Contains(text, "Failed (1)\n  • café · app\n    boom") {
				t.Errorf("text = %q", text)
			}
			if !strings.Contains(html, "<strong>café</strong>") || !strings.Contains(html, "&lt;script&gt;") || strings.Contains(html, "<script>") {
				t.Errorf("html = %q", html)
			}
		})
	}
}

func TestEmailWithoutTLS(t *testing.T) {
	addr, _, got := fakeSMTP(t, false, false)
	if res := sendEmail(t, emailSink("smtp", addr), nil, Report{Updated: 1}); res[0] != ResultSent {
		t.Fatalf("relay without a password = %v", res)
	}
	if m := <-got; m.tls || m.auth != "" || m.data == "" {
		t.Errorf("session = %+v", m)
	}

	addr, _, got = fakeSMTP(t, false, false)
	cfg := emailSink("smtp", addr)
	cfg.Username, cfg.Password = "bot", "s3cret"
	if res := sendEmail(t, cfg, nil, Report{Updated: 1}); res[0] != ResultFailed {
		t.Fatalf("password over plain text = %v", res)
	}
	if m := <-got; m.auth != "" || m.data != "" {
		t.Errorf("the password or the mail went out unencrypted: %+v", m)
	}
}

func TestEmailRejectsUntrustedCertificate(t *testing.T) {
	addr, _, got := fakeSMTP(t, true, false)
	if res := sendEmail(t, emailSink("smtps", addr), nil, Report{Updated: 1}); res[0] != ResultFailed {
		t.Errorf("results = %v", res)
	}
	<-got
}

func TestEmailHeadersCannotBeInjected(t *testing.T) {
	r := Report{Results: []Result{{Container: "x\r\nBcc: evil@example.com", Status: "failed"}}}
	from, to, err := addresses(emailSink("smtp", "h"))
	if err != nil {
		t.Fatal(err)
	}
	msg := string(message(from, to, r))
	// Neither the message nor any part may gain a Bcc header. (Text in a part's
	// body is harmless, and so is "bcc" inside the random boundary.)
	head, body, _ := strings.Cut(msg, "\r\n\r\n")
	for line := range strings.SplitSeq(head, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Errorf("header injected: %q", line)
		}
	}
	_, params, err := mime.ParseMediaType(textproto.MIMEHeader(parseHeader(strings.ReplaceAll(head, "\r\n", "\n"))).Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(strings.NewReader(body), params["boundary"])
	parts := 0
	for p, err := mr.NextRawPart(); err == nil; p, err = mr.NextRawPart() {
		parts++
		if p.Header.Get("Bcc") != "" {
			t.Errorf("part header injected: %v", p.Header)
		}
	}
	if parts != 2 {
		t.Errorf("%d parts", parts)
	}
	if sc := bufio.NewScanner(strings.NewReader(msg)); !sc.Scan() || !strings.HasPrefix(sc.Text(), "From: ") {
		t.Error("message does not start with headers")
	}
}

// emailParts decodes the plain text and HTML parts of a message.
func emailParts(t *testing.T, head, body string) (text, html string) {
	t.Helper()
	_, params, err := mime.ParseMediaType(textproto.MIMEHeader(parseHeader(head)).Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(strings.NewReader(body), params["boundary"])
	for {
		p, err := mr.NextRawPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(p))
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
			html = string(b)
		} else {
			text = string(b)
		}
	}
	if text == "" || html == "" {
		t.Fatalf("parts missing: %q", body)
	}
	return text, html
}

func parseHeader(head string) map[string][]string {
	h := map[string][]string{}
	for line := range strings.SplitSeq(head, "\n") {
		if k, v, ok := strings.Cut(line, ": "); ok {
			h[textproto.CanonicalMIMEHeaderKey(k)] = []string{strings.TrimSpace(v)}
		}
	}
	return h
}

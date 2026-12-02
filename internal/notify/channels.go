package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/version"
)

// Message size limits of the services, in bytes (Discord counts characters,
// so bytes err on the safe side).
const (
	slackLimit   = 3000 // text of a section block
	discordLimit = 2000 // content of a webhook message
	ntfyLimit    = 4096 // longer messages become attachments
	emailLimit   = 1 << 20
)

// post sends body to cfg.URL with the sink's own headers applied last.
func (d *Dispatcher) post(ctx context.Context, cfg config.Notification, body []byte, contentType string, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", version.UserAgent())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for k, v := range cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("endpoint returned %s", resp.Status)
	}
	return nil
}

func postJSON(ctx context.Context, d *Dispatcher, cfg config.Notification, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return d.post(ctx, cfg, body, "application/json", nil)
}

func (d *Dispatcher) sendSlack(ctx context.Context, cfg config.Notification, r Report) error {
	text := r.textWithin(slackLimit)
	return postJSON(ctx, d, cfg, map[string]any{
		"text": text,
		"blocks": []map[string]any{
			{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": "*" + r.Summary() + "*"}},
			{"type": "section", "text": map[string]string{"type": "plain_text", "text": text}},
		},
	})
}

func (d *Dispatcher) sendDiscord(ctx context.Context, cfg config.Notification, r Report) error {
	return postJSON(ctx, d, cfg, map[string]any{
		"content": r.textWithin(discordLimit),
		// Container names must never ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
}

// sendNtfy publishes to an ntfy topic URL such as https://ntfy.sh/my-topic.
// Failures get a high priority so they stand out on phones.
func (d *Dispatcher) sendNtfy(ctx context.Context, cfg config.Notification, r Report) error {
	priority, tags := "default", "white_check_mark"
	if r.failed() {
		priority, tags = "high", "warning"
	}
	return d.post(ctx, cfg, []byte(r.textWithin(ntfyLimit)), "text/plain; charset=utf-8", map[string]string{
		"Title":    mime.BEncoding.Encode("utf-8", r.Summary()),
		"Priority": priority,
		"Tags":     tags,
	})
}

// sendEmail delivers the report over SMTP. smtps:// uses TLS from the start;
// smtp:// upgrades with STARTTLS when the server offers it. A password is
// never sent without TLS.
func (d *Dispatcher) sendEmail(ctx context.Context, cfg config.Notification, r Report) error {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return err
	}
	from, to, err := addresses(cfg)
	if err != nil {
		return err
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = map[string]string{"smtp": "587", "smtps": "465"}[u.Scheme]
	}
	tlsConfig := &tls.Config{ServerName: host, RootCAs: d.roots, MinVersion: tls.VersionTLS12}

	conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	// net/smtp knows nothing about contexts; a deadline bounds every step.
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(time.Minute)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return err
	}
	encrypted := u.Scheme == "smtps"
	if encrypted {
		conn = tls.Client(conn, tlsConfig)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()

	if !encrypted {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("starttls: %w", err)
			}
			encrypted = true
		}
	}
	if cfg.Username != "" {
		if !encrypted {
			return errors.New("the server does not offer STARTTLS; refusing to send the password unencrypted")
		}
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, host)); err != nil {
			return fmt.Errorf("auth: %w", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt.Address); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(message(from, to, r)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func addresses(cfg config.Notification) (*mail.Address, []*mail.Address, error) {
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return nil, nil, fmt.Errorf("from: %w", err)
	}
	var to []*mail.Address
	for _, s := range cfg.To {
		a, err := mail.ParseAddress(s)
		if err != nil {
			return nil, nil, fmt.Errorf("to: %w", err)
		}
		to = append(to, a)
	}
	return from, to, nil
}

func message(from *mail.Address, to []*mail.Address, r Report) []byte {
	var rcpts []string
	for _, a := range to {
		rcpts = append(rcpts, a.String())
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(rcpts, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", r.Summary()))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(r.textWithin(emailLimit), "\n", "\r\n")))
	_ = qp.Close()
	return b.Bytes()
}

// certPool is nil (the system roots) outside tests.
type certPool = *x509.CertPool

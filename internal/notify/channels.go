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
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"time"

	"github.com/sasho132/drydock/internal/config"
	"github.com/sasho132/drydock/internal/version"
)

// ntfyLimit is ntfy's message size in bytes; longer ones become attachments.
const ntfyLimit = 4096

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

// sendNtfy publishes to an ntfy topic URL such as https://ntfy.sh/my-topic.
// The title sums the run up; the body lists containers by outcome as plain
// text, which is what phones show. Failures get a high priority so they stand
// out, and the tag's emoji shows the worst outcome.
func (d *Dispatcher) sendNtfy(ctx context.Context, cfg config.Notification, r Report) error {
	priority := "default"
	if r.failed() {
		priority = "high"
	}
	return d.post(ctx, cfg, []byte(r.Text(ntfyLimit)), "text/plain; charset=utf-8", map[string]string{
		"Title":    mime.BEncoding.Encode("utf-8", r.Summary()),
		"Priority": priority,
		"Tags":     r.ntfyTag(),
	})
}

// ntfyTag is an emoji name ntfy shows before the title.
func (r Report) ntfyTag() string {
	switch {
	case r.Failed > 0:
		return "rotating_light"
	case r.RolledBack > 0:
		return "leftwards_arrow_with_hook"
	case r.Updated > 0:
		return "white_check_mark"
	case r.Pending > 0:
		return "hourglass_flowing_sand"
	}
	return "zzz"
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

// certPool is nil (the system roots) outside tests.
type certPool = *x509.CertPool

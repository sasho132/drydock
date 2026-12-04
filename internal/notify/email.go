package notify

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
)

// emailLimit bounds the plain text part, in bytes.
const emailLimit = 1 << 20

// message builds the email: the summary as the subject, and the report both
// as an HTML card and as plain text for mail apps that do not show HTML.
func message(from *mail.Address, to []*mail.Address, r Report) []byte {
	var rcpts []string
	for _, a := range to {
		rcpts = append(rcpts, a.String())
	}
	var b bytes.Buffer
	parts := multipart.NewWriter(&b)
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(rcpts, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", r.Summary()))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&b, "MIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=%s\r\n\r\n", parts.Boundary())

	text := r.Text(emailLimit) + "\n\n" + footer(r)
	writePart(parts, "text/plain; charset=utf-8", func(w io.Writer) {
		_, _ = io.WriteString(w, strings.ReplaceAll(text, "\n", "\r\n"))
	})
	writePart(parts, "text/html; charset=utf-8", func(w io.Writer) {
		_ = emailHTML.Execute(w, r.emailView())
	})
	_ = parts.Close()
	return b.Bytes()
}

// writePart adds one quoted-printable part; the last one added is the one
// mail apps prefer.
func writePart(parts *multipart.Writer, contentType string, body func(io.Writer)) {
	w, _ := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {contentType},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	qp := quotedprintable.NewWriter(w)
	body(qp)
	_ = qp.Close()
}

type emailSection struct {
	Title  string
	Colour template.CSS
	Items  []emailItem
}

type emailItem struct {
	Container, Image, Change, Reason string
}

type emailData struct {
	Title    string
	Colour   template.CSS
	When     string
	Sections []emailSection
	UpToDate int
	Footer   string
}

func css(colour int) template.CSS { return template.CSS(fmt.Sprintf("#%06X", colour)) }

func (r Report) emailView() emailData {
	v := emailData{Title: r.Title(), Colour: css(r.colour()), UpToDate: r.UpToDate, Footer: footer(r)}
	if !r.StartedAt.IsZero() {
		v.When = r.StartedAt.Format("Mon 2 Jan 2006, 15:04 MST")
	}
	for _, s := range r.sections() {
		es := emailSection{Title: fmt.Sprintf("%s (%d)", s.title, len(s.results)), Colour: css(s.colour)}
		for _, res := range s.results {
			es.Items = append(es.Items, emailItem{res.Container, res.Image, idChange(res), reason(res)})
		}
		v.Sections = append(v.Sections, es)
	}
	return v
}

// emailHTML uses tables and inline styles, which is what mail apps render
// reliably. html/template escapes every value.
var emailHTML = template.Must(template.New("email").Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"></head>
<body style="margin:0;padding:24px 12px;background:#f2f3f5;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#1c2024">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:640px;margin:0 auto;background:#ffffff;border-radius:8px;border-top:4px solid {{.Colour}}">
<tr><td style="padding:20px 24px 8px">
<div style="font-size:12px;font-weight:600;letter-spacing:.04em;text-transform:uppercase;color:#80838d">Drydock</div>
<div style="font-size:20px;font-weight:600;margin-top:4px">{{.Title}}</div>
{{- if .When}}<div style="font-size:13px;color:#60646c;margin-top:4px">{{.When}}</div>{{end}}
</td></tr>
{{- range .Sections}}
<tr><td style="padding:16px 24px 0">
<div style="font-size:14px;font-weight:600;color:{{.Colour}};padding-bottom:6px">{{.Title}}</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:14px">
{{- range .Items}}
<tr><td style="padding:8px 0;border-top:1px solid #e8e8ec">
<div><strong>{{.Container}}</strong> <span style="color:#60646c;font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12px">{{.Image}}</span></div>
{{- if .Change}}<div style="font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12px;color:#60646c;margin-top:2px">{{.Change}}</div>{{end}}
{{- if .Reason}}<div style="margin-top:2px;color:#3a3d45">{{.Reason}}</div>{{end}}
</td></tr>
{{- end}}
</table>
</td></tr>
{{- end}}
{{- if .UpToDate}}
<tr><td style="padding:16px 24px 0;font-size:14px;color:#60646c">Up to date: {{.UpToDate}}</td></tr>
{{- end}}
<tr><td style="padding:20px 24px;font-size:12px;color:#80838d">{{.Footer}}</td></tr>
</table>
</body></html>
`))

package digest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	htmltemplate "html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"teampages/internal/i18n"
	texttemplate "text/template"
	"time"
)

// Item is one line of a digest: plain text and the app link it opens.
type Item struct{ Text, URL string }

// Section groups items under a heading; More counts items left out by the cap.
type Section struct {
	Title string
	Items []Item
	More  int
}

// Content is everything a digest shows; it never carries page content beyond titles.
type Content struct {
	Greeting, Period string
	Lang             string
	Sections         []Section
	Settings, Unsub  string
}

// Mail is one digest message ready to be encoded.
type Mail struct {
	From    string
	To      mail.Address
	Subject string
	Date    time.Time
	Unsub   string
	Content Content
}

var oneLine = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

var funcs = map[string]any{"line": oneLine.Replace, "tv": i18n.Phrase}

var textBody = texttemplate.Must(texttemplate.New("text").Funcs(funcs).Parse(`{{tv .Lang "Chào {0}," (line .Greeting)}}

{{tv .Lang "Đây là tóm tắt hoạt động {0} của bạn trên Artifold." .Period}}
{{range .Sections}}
{{.Title}}
{{range .Items}}- {{line .Text}}
  {{.URL}}
{{end}}{{if .More}}{{tv $.Lang "... và {0} mục khác" .More}}
{{end}}{{end}}
{{tv .Lang "Đổi tần suất email: {0}" .Settings}}
{{tv .Lang "Huỷ đăng ký: {0}" .Unsub}}
`))

var htmlBody = htmltemplate.Must(htmltemplate.New("html").Funcs(funcs).Parse(`<!DOCTYPE html>
<html lang="{{if eq .Lang "en"}}en{{else}}vi{{end}}"><head><meta charset="utf-8"><title>{{tv .Lang "Tóm tắt Artifold"}}</title></head>
<body style="font-family:sans-serif;color:#222;max-width:600px;margin:0 auto;padding:16px">
<p>{{tv .Lang "Chào {0}," (line .Greeting)}}</p>
<p>{{tv .Lang "Đây là tóm tắt hoạt động {0} của bạn trên Artifold." .Period}}</p>
{{range .Sections}}<h2 style="font-size:16px;margin:24px 0 8px">{{.Title}}</h2>
<ul style="padding-left:20px;margin:0">
{{range .Items}}<li style="margin:4px 0"><a href="{{.URL}}">{{line .Text}}</a></li>
{{end}}{{if .More}}<li style="margin:4px 0;color:#666">{{tv $.Lang "... và {0} mục khác" .More}}</li>
{{end}}</ul>
{{end}}<p style="margin-top:32px;font-size:12px;color:#666"><a href="{{.Settings}}">{{tv .Lang "Đổi tần suất email"}}</a> · <a href="{{.Unsub}}">{{tv .Lang "Huỷ đăng ký"}}</a></p>
</body></html>
`))

// Build encodes m as a multipart/alternative message with CRLF line ends; every header is ASCII.
func (m Mail) Build() ([]byte, error) {
	from, err := mail.ParseAddress(m.From)
	if err != nil {
		return nil, fmt.Errorf("from address: %w", err)
	}
	to, err := mail.ParseAddress(m.To.Address)
	if err != nil || strings.ContainsAny(m.To.Address, "\r\n<>") {
		return nil, fmt.Errorf("recipient address %q is not valid", m.To.Address)
	}
	to.Name = m.To.Name
	c := m.Content
	c.Unsub = m.Unsub
	var text, html bytes.Buffer
	if err := textBody.Execute(&text, c); err != nil {
		return nil, err
	}
	if err := htmlBody.Execute(&html, c); err != nil {
		return nil, err
	}
	id, err := messageID(from.Address)
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, part := range []struct{ typ, s string }{{"text/plain", text.String()}, {"text/html", html.String()}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.typ + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write([]byte(part.s)); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, h := range [][2]string{
		{"From", from.String()},
		{"To", to.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", oneLine.Replace(m.Subject))},
		{"Date", m.Date.Format(time.RFC1123Z)},
		{"Message-ID", id},
		{"MIME-Version", "1.0"},
		{"Auto-Submitted", "auto-generated"},
		{"List-Unsubscribe", "<" + oneLine.Replace(m.Unsub) + ">"},
		{"List-Unsubscribe-Post", "List-Unsubscribe=One-Click"},
		{"Content-Type", `multipart/alternative; boundary="` + mw.Boundary() + `"`},
	} {
		out.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

func messageID(from string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	_, host, _ := strings.Cut(from, "@")
	return "<" + hex.EncodeToString(b) + "@" + host + ">", nil
}

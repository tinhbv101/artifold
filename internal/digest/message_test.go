package digest

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func sampleMail() Mail {
	return Mail{
		From:    "Artifold <digest@example.test>",
		To:      mail.Address{Name: "Evil\r\nBcc: x@example.test", Address: "an@example.test"},
		Subject: "Tóm tắt hoạt động hôm nay",
		Date:    time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC),
		Unsub:   "https://app.example.test/digest/unsubscribe/1.2.abc",
		Content: Content{
			Greeting: "An\r\nBcc: y@example.test",
			Period:   "hôm nay",
			Sections: []Section{{Title: "Thông báo chưa đọc", Items: []Item{
				{Text: "Bình nhắc bạn trong “Kế hoạch <b>Q1</b>\r\nBcc: z@example.test”", URL: "https://app.example.test/a/p1"},
			}}},
			Settings: "https://app.example.test/keys",
		},
	}
}

func TestBuildIsValidMultipartAlternative(t *testing.T) {
	raw, err := sampleMail().Build()
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	subj, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if err != nil || subj != "Tóm tắt hoạt động hôm nay" {
		t.Errorf("subject = %q, %v", subj, err)
	}
	for _, line := range strings.Split(string(raw[:bytes.Index(raw, []byte("\r\n\r\n"))]), "\r\n") {
		for _, c := range line {
			if c > 127 {
				t.Fatalf("raw non-ASCII header line %q", line)
			}
		}
	}
	for k := range h {
		if k == "Bcc" {
			t.Fatalf("injected header: %v", h)
		}
	}
	to, err := h.AddressList("To")
	if err != nil || len(to) != 1 || to[0].Address != "an@example.test" {
		t.Errorf("to = %v, %v", to, err)
	}
	if h.Get("List-Unsubscribe") != "<https://app.example.test/digest/unsubscribe/1.2.abc>" || h.Get("List-Unsubscribe-Post") != "List-Unsubscribe=One-Click" {
		t.Errorf("list headers %q %q", h.Get("List-Unsubscribe"), h.Get("List-Unsubscribe-Post"))
	}
	if h.Get("MIME-Version") != "1.0" || h.Get("Message-Id") == "" || h.Get("Date") == "" || h.Get("Auto-Submitted") != "auto-generated" {
		t.Errorf("headers %v", h)
	}
	mt, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q %v", mt, err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var types []string
	bodies := map[string]string{}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		ct, cp, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if cp["charset"] != "utf-8" {
			t.Errorf("%s charset %q", ct, cp["charset"])
		}
		b, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, ct)
		bodies[ct] = string(b)
	}
	if strings.Join(types, ",") != "text/plain,text/html" {
		t.Fatalf("parts %v", types)
	}
	text, html := bodies["text/plain"], bodies["text/html"]
	if !strings.Contains(text, "Bình nhắc bạn trong “Kế hoạch <b>Q1</b> Bcc: z@example.test”") || !strings.Contains(text, "https://app.example.test/a/p1") {
		t.Errorf("text part:\n%s", text)
	}
	if !strings.Contains(text, "https://app.example.test/digest/unsubscribe/1.2.abc") {
		t.Errorf("text lacks unsubscribe link:\n%s", text)
	}
	if strings.Contains(html, "<b>Q1") || !strings.Contains(html, "&lt;b&gt;Q1") || !strings.Contains(html, `href="https://app.example.test/a/p1"`) {
		t.Errorf("html part not escaped:\n%s", html)
	}
	if !strings.Contains(html, `lang="vi"`) || !strings.Contains(html, "Huỷ đăng ký") {
		t.Errorf("html part:\n%s", html)
	}
}

func TestBuildRejectsBadAddress(t *testing.T) {
	m := sampleMail()
	m.To.Address = "an@example.test>\r\nBcc: x@example.test"
	if _, err := m.Build(); err == nil {
		t.Fatal("bad recipient accepted")
	}
}

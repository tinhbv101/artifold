package calfeed

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRenderGolden(t *testing.T) {
	stamp := time.Date(2026, 12, 21, 14, 5, 9, 0, time.FixedZone("ICT", 7*3600))
	got := string(Render("Việc của An", "", stamp, []Item{
		{UID: "p1-c1@app.example.test", Date: "2026-12-24", Summary: "Họp, chuẩn bị; xong", Description: "Bảng: Dự án\\Q1\nCột: Cần làm", URL: "https://app.example.test/a/p1"},
		{UID: "p1-c2@app.example.test", Date: "2026-12-31", Summary: "Tổng kết", URL: "https://app.example.test/a/p1"},
	}))
	want := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"PRODID:-//Artifold//Lich viec//VI\r\n" +
		"CALSCALE:GREGORIAN\r\n" +
		"METHOD:PUBLISH\r\n" +
		"X-WR-CALNAME:Việc của An\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:p1-c1@app.example.test\r\n" +
		"DTSTAMP:20261221T070509Z\r\n" +
		"DTSTART;VALUE=DATE:20261224\r\n" +
		"DTEND;VALUE=DATE:20261225\r\n" +
		"SUMMARY:Họp\\, chuẩn bị\\; xong\r\n" +
		"DESCRIPTION:Bảng: Dự án\\\\Q1\\nCột: Cần làm\r\n" +
		"URL:https://app.example.test/a/p1\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:p1-c2@app.example.test\r\n" +
		"DTSTAMP:20261221T070509Z\r\n" +
		"DTSTART;VALUE=DATE:20261231\r\n" +
		"DTEND;VALUE=DATE:20270101\r\n" +
		"SUMMARY:Tổng kết\r\n" +
		"URL:https://app.example.test/a/p1\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFoldAt75Octets(t *testing.T) {
	ascii := fold("SUMMARY:" + strings.Repeat("a", 80))
	if want := "SUMMARY:" + strings.Repeat("a", 67) + "\r\n " + strings.Repeat("a", 13) + "\r\n"; ascii != want {
		t.Errorf("ascii fold = %q", ascii)
	}
	vi := fold("SUMMARY:" + strings.Repeat("ệ", 34))
	if want := "SUMMARY:" + strings.Repeat("ệ", 22) + "\r\n " + strings.Repeat("ệ", 12) + "\r\n"; vi != want {
		t.Errorf("vietnamese fold = %q", vi)
	}
	long := "DESCRIPTION:" + strings.Repeat("Cập nhật tiến độ dự án đường cao tốc Bắc–Nam, giai đoạn hai. ", 6)
	out := fold(long)
	if !strings.HasSuffix(out, "\r\n") {
		t.Fatal("no CRLF")
	}
	lines := strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n")
	if len(lines) < 5 {
		t.Fatalf("lines = %d", len(lines))
	}
	for i, l := range lines {
		if len(l) > 75 || !utf8.ValidString(l) || (i > 0 && l[0] != ' ') {
			t.Errorf("line %d (%d octets) = %q", i, len(l), l)
		}
	}
	if strings.ReplaceAll(out, "\r\n ", "") != long+"\r\n" {
		t.Error("unfolding does not give the original line")
	}
	if fold("UID:x") != "UID:x\r\n" {
		t.Error("short line changed")
	}
}

func TestEscapeText(t *testing.T) {
	if got := escape("a\\b;c,d\r\ne\nf"); got != `a\\b\;c\,d\ne\nf` {
		t.Errorf("escape = %q", got)
	}
}

package i18n

import (
	"errors"
	"fmt"
	"testing"
)

func TestLocalizeTextTranslatesGoMessages(t *testing.T) {
	for in, want := range map[string]string{
		"invalid input: tên trang tính \"Kế hoạch\" đã có":                              "invalid input: sheet name \"Kế hoạch\" already exists",
		"mỗi chuỗi có tối đa 50 trả lời":                                                "each thread has at most 50 replies",
		"dữ liệu không hợp lệ":                                                          "invalid data",
		"live: thao tác 3: trường color không được hỗ trợ":                              "live: operation 3: field color is not supported",
		"Không ghi được câu trả lời: người được giao phải là thành viên xem được trang": "Could not record the answer: assignees must be members who can view the page",
		"plain english stays": "plain english stays",
	} {
		if got := LocalizeText(in, EN); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
		if got := LocalizeText(in, VI); got != in {
			t.Errorf("vi changed %q to %q", in, got)
		}
	}
}

func TestShortMessagesOnlyMatchWholeText(t *testing.T) {
	if got := LocalizeText("Kế hoạch không", EN); got != "Kế hoạch không" {
		t.Fatalf("a short word inside other text was translated: %q", got)
	}
	if got := LocalizeText("không", EN); got != "no" {
		t.Fatalf("whole short text = %q", got)
	}
}

func TestLocalizeFallsBackToTheMessageCatalog(t *testing.T) {
	err := fmt.Errorf("%w: tệp rỗng", errors.New("invalid input"))
	if got := Localize(err, EN); got != "invalid input: empty file" {
		t.Fatalf("got %q", got)
	}
}

func TestMessageCatalogKeepsVerbs(t *testing.T) {
	for vi, en := range messagesEN {
		if a, b := sortedVerbs(vi), sortedVerbs(en); a != b {
			t.Errorf("%q vs %q", vi, en)
		}
	}
}

func TestPageErrorsWrittenInEnglishReachVietnameseReaders(t *testing.T) {
	err := fmt.Errorf("invalid input: comment must be 1-%d characters", 2000)
	if got, want := LocalizePage(err, VI), "dữ liệu không hợp lệ: bình luận phải có 1-2000 ký tự"; got != want {
		t.Errorf("vi = %q, want %q", got, want)
	}
	if got := LocalizePage(err, EN); got != err.Error() {
		t.Errorf("en = %q", got)
	}
	for en, vi := range load("messages.vi.json") {
		if sortedVerbs(en) != sortedVerbs(vi) {
			t.Errorf("%q and %q differ in verbs", en, vi)
		}
	}
}

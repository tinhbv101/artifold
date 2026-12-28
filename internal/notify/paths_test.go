package notify

import (
	"testing"

	"teampages/internal/i18n"
)

func TestReadingPathNoticesSayOnlyTheNameAndTheDay(t *testing.T) {
	note := func(r EventRef) Note {
		n, err := EventNotes(r, 1, []int64{2})
		if err != nil {
			t.Fatal(err)
		}
		return n[0]
	}
	const one = "/paths/AB%20C"
	for _, c := range []struct {
		n            Note
		vi, en, path string
	}{
		{note(PathRef("AB C", 0, "Người mới", "")), "An giao cho bạn lộ trình đọc “Người mới”. Người tạo và người phụ trách thấy bạn xong bước nào, kể cả bài đã đạt", "An put you on the reading path “Người mới”. Its author and those in charge see which steps you finish, passed quizzes included", one},
		{note(PathRef("AB C", 0, "Người mới", "2027-01-01")), "An giao cho bạn lộ trình đọc “Người mới”, nên xong trước hết ngày 01/01/2027. Người tạo và người phụ trách thấy bạn xong bước nào, kể cả bài đã đạt", "An put you on the reading path “Người mới”, to finish by Jan 1, 2027. Its author and those in charge see which steps you finish, passed quizzes included", one},
		{note(PathsSoon("AB C", 0, "Người mới", "2027-01-01", nil)), "Lộ trình đọc “Người mới” của bạn còn bước chưa xong, hạn là 01/01/2027", "Your reading path “Người mới” still has open steps, the day is Jan 1, 2027", one},
		{note(PathsSoon("AB C", 0, "Người mới", "2027-01-01", []string{"B", "C", "D"})), "Lộ trình đọc “Người mới” và 3 lộ trình khác của bạn còn bước chưa xong, hạn là 01/01/2027", "Your reading path “Người mới” still has open steps, the day is Jan 1, 2027; other paths too: 3", "/paths"},
		{note(EventRef{What: PathPast, ID: "AB C", Title: "Người mới"}), "An đã giao cho bạn lộ trình đọc “Người mới”, nay bạn không còn trong lộ trình đó", "An had put you on the reading path “Người mới”; you are no longer on it", ""},
	} {
		if got := EventText(i18n.VI, c.n, "An"); got != c.vi {
			t.Errorf("vi = %q", got)
		}
		if got := EventText(i18n.EN, c.n, "An"); got != c.en {
			t.Errorf("en = %q", got)
		}
		if got := EventPath(c.n); got != c.path {
			t.Errorf("path = %q", got)
		}
	}
}

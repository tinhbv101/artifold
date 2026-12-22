package importer

import "testing"

func TestStatusSpeaksTheReadersLanguage(t *testing.T) {
	st := Status{Error: "tệp Word trong tệp nén chưa được hỗ trợ, hãy tải lên riêng", Skipped: []Skipped{
		{"Ảnh đẹp.bmp", "không tìm thấy ảnh"}, {"Bảng.csv", "chỉ nhập 100 dòng đầu"}}}
	en := st.In("en")
	for _, got := range []string{en.Error, en.Skipped[0].Reason, en.Skipped[1].Reason} {
		for _, r := range got {
			if r > 127 {
				t.Errorf("still Vietnamese: %q", got)
				break
			}
		}
	}
	if en.Skipped[0].Name != "Ảnh đẹp.bmp" {
		t.Errorf("file name changed: %q", en.Skipped[0].Name)
	}
	if st.Skipped[0].Reason != "không tìm thấy ảnh" || st.In("vi").Error != st.Error {
		t.Error("the stored status changed")
	}
}

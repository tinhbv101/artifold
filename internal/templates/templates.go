// Package templates holds the starter pages offered by "Trang mới": a live page shell plus its seed file.
package templates

import (
	"cmp"
	"embed"
	"fmt"
	"html"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

//go:embed seeds/*.json
var seeds embed.FS

// Template is one starter page; Kind is the live kind its shell loads.
type Template struct {
	Name        string  `json:"name"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Kind        string  `json:"kind"`
	Preview     Preview `json:"-"`
}

var all = func() []Template {
	ts := []Template{
		{"retro", "Họp nhìn lại", "Ba cột Tốt, Chưa tốt, Hành động với ghi chú dán", live.Board.Name, Preview{}},
		{"kien-truc", "Kiến trúc hệ thống", "Người dùng, cổng API, dịch vụ, hàng đợi và cơ sở dữ liệu", live.Board.Name, Preview{}},
		{"luu-do-phe-duyet", "Lưu đồ phê duyệt", "Quy trình gửi, duyệt, từ chối và lưu hồ sơ", live.Board.Name, Preview{}},
		{"so-do-er", "Sơ đồ ER mẫu", "Bảng khách hàng, đơn hàng, sản phẩm với khoá và quan hệ", live.Board.Name, Preview{}},
		{"mind-map", "Sơ đồ tư duy", "Một chủ đề trung tâm và các nhánh ý tưởng", live.Board.Name, Preview{}},
		{"landing-page", "Trang giới thiệu", "Một trang web với phần mở đầu, tính năng và lời kêu gọi", design.Kind.Name, Preview{}},
		{"app-3-man-hinh", "Ứng dụng 3 màn hình", "Ba màn hình điện thoại nối với nhau để bấm thử", design.Kind.Name, Preview{}},
		{"slide-5-trang", "Bài trình bày 5 trang", "Năm trang chiếu: mở đầu, vấn đề, giải pháp, kế hoạch, kết", design.Kind.Name, Preview{}},
		{"ngan-sach", "Ngân sách", "Thu chi theo hạng mục, có công thức và dòng tổng", sheet.Kind.Name, Preview{}},
		{"theo-doi-cong-viec", "Theo dõi công việc", "Việc, người phụ trách, hạn chót và trạng thái", sheet.Kind.Name, Preview{}},
		{"tai-lieu-trong", "Tài liệu trống", "Một tài liệu để cùng viết: tiêu đề, danh sách, bảng, ảnh", doc.Kind.Name, Preview{}},
		{"bien-ban-hop", "Biên bản họp", "Thời gian, người tham dự, nội dung, quyết định và việc cần làm", doc.Kind.Name, Preview{}},
		{"bang-viec", "Bảng việc", "Các cột trạng thái, thẻ việc có người phụ trách, hạn chót, nhãn và danh sách kiểm", tasks.Kind.Name, Preview{}},
		{"bieu-mau-khao-sat", "Biểu mẫu khảo sát", "Câu hỏi chữ, lựa chọn, ngày, số và chấm điểm; câu trả lời vào một bảng tính", form.Kind.Name, Preview{}},
		{"co-so-du-lieu", "Cơ sở dữ liệu", "Bảng dữ liệu có thuộc tính, dạng bảng, bảng Kanban, lịch, thư viện và trang nội dung cho từng dòng", livedb.Kind.Name, Preview{}},
		{"bang-dieu-khien", "Bảng điều khiển", "Thẻ số, biểu đồ và bảng lấy dữ liệu trực tiếp từ bảng tính và cơ sở dữ liệu", dashboard.Kind.Name, Preview{}},
	}
	for i := range ts {
		ts[i].Preview = preview(ts[i].Kind, seed(ts[i].Name))
	}
	return ts
}()

// List returns every template in gallery order.
func List() []Template { return all }

func find(name string) (Template, bool) {
	for _, t := range all {
		if t.Name == name {
			return t, true
		}
	}
	return Template{}, false
}

func seed(name string) []byte {
	b, err := seeds.ReadFile("seeds/" + name + ".json")
	if err != nil {
		panic(err)
	}
	return b
}

var shells = map[string]struct {
	seedFile, css, root string
	scripts             []string
}{
	live.Board.Name:     {live.Board.SeedFile, "whiteboard@1.css", "board", []string{"whiteboard@1.js"}},
	sheet.Kind.Name:     {sheet.Kind.SeedFile, "sheet@1.css", "sheet", []string{"live@1.js", "sheet-engine@1.js", "sheet-edit@1.js", "sheet-extras@1.js", "sheet@1.js"}},
	design.Kind.Name:    {design.Kind.SeedFile, "design@1.css", "design", []string{"live@1.js", "design-edit@1.js", "design-comments@1.js", "design-text@1.js", "design@1.js"}},
	doc.Kind.Name:       {doc.Kind.SeedFile, "doc@1.css", "doc", []string{"live@1.js", "sheet-engine@1.js", "doc-edit@1.js", "design-comments@1.js", "doc@1.js"}},
	tasks.Kind.Name:     {tasks.Kind.SeedFile, "tasks@1.css", "tasks", []string{"live@1.js", "sheet-engine@1.js", "design-comments@1.js", "tasks-edit@1.js", "tasks@1.js"}},
	form.Kind.Name:      {form.Kind.SeedFile, "form@1.css", "form", []string{"live@1.js", "sheet-engine@1.js", "form-edit@1.js", "form@1.js"}},
	livedb.Kind.Name:    {livedb.Kind.SeedFile, "db@1.css", "db", []string{"live@1.js", "sheet-engine@1.js", "doc-edit@1.js", "db-edit@1.js", "db-body@1.js", "db-ui@1.js", "db@1.js"}},
	dashboard.Kind.Name: {dashboard.Kind.SeedFile, "dashboard@1.css", "dashboard", []string{"live@1.js", "sheet-engine@1.js", "sheet-extras@1.js", "dashboard@1.js"}},
}

// Files returns the file set of a new page made from the named template.
func Files(name string) ([]pages.File, error) {
	t, ok := find(name)
	if !ok {
		return nil, fmt.Errorf("%w: không có mẫu %q", pages.ErrInvalid, name)
	}
	return Shell(t.Kind, t.Title, seed(name)), nil
}

// Shell returns the files of a new live page of kind; a nil seed leaves the seed file out.
func Shell(kind, title string, seed []byte) []pages.File {
	s := shells[kind]
	var b strings.Builder
	fmt.Fprintf(&b, "<!DOCTYPE html>\n<html lang=\"vi\">\n<head>\n<meta charset=\"utf-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>%s</title>\n<link rel=\"stylesheet\" href=\"_rt/%s\">\n", html.EscapeString(title), s.css)
	for _, js := range s.scripts {
		fmt.Fprintf(&b, "<script src=\"_rt/%s\" defer></script>\n", js)
	}
	fmt.Fprintf(&b, "</head>\n<body>\n<div id=\"%s\"></div>\n</body>\n</html>\n", s.root)
	files := []pages.File{{Path: "index.html", Data: []byte(b.String())}}
	if seed != nil {
		files = append(files, pages.File{Path: s.seedFile, Data: seed})
	}
	return files
}

// Apply swaps in the named template's files and default title; an empty name leaves the upload as it is.
func Apply(name, title string, files []pages.File) (string, []pages.File, error) {
	if name == "" {
		return title, files, nil
	}
	if len(files) > 0 {
		return "", nil, fmt.Errorf("%w: chọn mẫu hoặc tải tệp lên, không dùng cả hai", pages.ErrInvalid)
	}
	t, ok := find(name)
	if !ok {
		return "", nil, fmt.Errorf("%w: không có mẫu %q", pages.ErrInvalid, name)
	}
	files, err := Files(name)
	return cmp.Or(strings.TrimSpace(title), t.Title), files, err
}

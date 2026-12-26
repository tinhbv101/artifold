package web

import (
	"log"
	"net/http"
)

type tourStep struct {
	Title, Body string
	show        func(v viewData) bool
}

type tourView struct {
	Name  string
	Steps []tourStep
}

func isMember(v viewData) bool   { return !v.User.External }
func isGuest(v viewData) bool    { return v.User.External }
func canEdit(v viewData) bool    { return v.CanEdit && v.Page.LockedAt == nil }
func cannotEdit(v viewData) bool { return !canEdit(v) }
func canSuggest(v viewData) bool { return !v.CanEdit && !v.Page.ViewOnly && v.Page.LockedAt == nil }
func canDiscuss(v viewData) bool { return !v.Page.ViewOnly }

var tours = map[string][]tourStep{
	"list": {
		{"Danh sách trang", "“Trang của tôi” là trang của bạn, “Chia sẻ với tôi” là trang được chia sẻ với bạn, “Cả nhóm” là trang mở cho cả nhóm.", isMember},
		{"Trang dành cho bạn", "Đây là những trang bạn được mời vào. Bấm tên một trang để mở.", isGuest},
		{"Tạo trang đầu tiên", "Bấm “Trang mới”, rồi chọn một mẫu: bảng trắng, tài liệu, bảng tính, bảng việc… hoặc tải lên tệp HTML.", isMember},
		{"Tìm nhanh", "Gõ vào ô “Tìm trang” để tìm theo tên và nội dung, không cần gõ dấu. Nhấn ⌘K hoặc Ctrl+K để mở nhanh một trang từ bất cứ đâu.", isMember},
		{"Tìm trang", "Gõ vào ô “Tìm trang” để tìm trong các trang bạn được mời, không cần gõ dấu.", isGuest},
		{"Sắp xếp trang", "“Cây trang” ở thanh bên cho thấy trang cha và trang con. Dùng “Thư mục mới” và thẻ để gom các trang cùng chủ đề.", isMember},
		{"Cần giúp?", "Mở “Trợ giúp” để tìm bài hướng dẫn. Nút “?” cạnh mỗi tính năng mở đúng bài về tính năng đó.", nil},
	},
	"board": {
		{"Vẽ lên bảng", "Chọn “Hình”, “Ghi chú”, “Chữ” hoặc “Mũi tên” trên thanh công cụ rồi bấm lên bảng. Mọi người thấy thay đổi ngay.", canEdit},
		{"Bạn đang xem bảng", "Kéo để di chuyển, dùng “Phóng to” và “Thu nhỏ” để xem gần hoặc xa. Bấm “Vừa khung” để thấy cả bảng.", cannotEdit},
		{"Tạo sơ đồ nhanh", "Mở “Thư viện” để lấy hình có sẵn, hoặc “Dán Mermaid” để biến mã Mermaid thành sơ đồ sửa được.", canEdit},
		{"Bàn luận tại chỗ", "Bấm “Bình luận” rồi bấm vào một điểm hoặc một hình để ghim góp ý. Gõ @ để nhắc tên đồng nghiệp.", canEdit},
		{"Cùng xem một chỗ", "Bấm ảnh đại diện của một người trên bảng để đi theo màn hình của họ. Nhấn Esc để dừng.", nil},
		{"Xem lại bản cũ", "Bấm “Lịch sử” phía trên bảng để xem các bản lưu tự động.", isMember},
	},
	"doc": {
		{"Bắt đầu viết", "Bấm vào trang và gõ. Gõ # rồi dấu cách để tạo tiêu đề, dấu trừ rồi dấu cách để tạo danh sách.", canEdit},
		{"Góp ý cho tài liệu", "Bạn không sửa thẳng được, nhưng có thể gõ vào tài liệu: thay đổi thành đề xuất để người sửa duyệt.", canSuggest},
		{"Bình luận từng đoạn", "Bấm dấu + cạnh một đoạn (“Bình luận khối này”) để góp ý. Gõ @ để nhắc tên đồng nghiệp.", canDiscuss},
		{"Sửa mà không ghi đè", "Bật “Đề xuất” để thay đổi của bạn chờ duyệt, hoặc mở “Bản nháp riêng” để viết kín rồi xuất bản sau.", canEdit},
		{"Liên kết trang khác", "Gõ hai dấu ngoặc vuông [[ để chèn liên kết tới một trang khác.", canEdit},
		{"Xem lại bản cũ", "Bấm “Lịch sử” phía trên tài liệu để xem các bản lưu tự động.", isMember},
	},
}

func stepsFor(name string, v viewData) []tourStep {
	var out []tourStep
	for _, s := range tours[name] {
		if s.show == nil || s.show(v) {
			out = append(out, s)
		}
	}
	return out
}

func (h pageHandlers) tour(r *http.Request, v viewData, name string) *tourView {
	if len(tours[name]) == 0 {
		return nil
	}
	seen, err := h.d.Auth.TourSeen(r.Context(), v.User.ID, name)
	if err != nil {
		log.Printf("tour %s: %v", name, err)
		return nil
	}
	steps := stepsFor(name, v)
	if seen || len(steps) == 0 {
		return nil
	}
	return &tourView{name, steps}
}

func (h helpHandlers) finishTour(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("tour")
	if len(tours[name]) == 0 {
		http.NotFound(w, r)
		return
	}
	if err := h.d.Auth.FinishTour(r.Context(), h.data(r, "").User.ID, name); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h helpHandlers) restartTours(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Auth.ResetTours(r.Context(), h.data(r, "").User.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

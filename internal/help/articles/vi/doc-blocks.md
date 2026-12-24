# Khung ghi chú, mục thu gọn, mã, sơ đồ và công thức

Các kiểu khối giúp tài liệu dễ đọc hơn. Tất cả đều dùng được trong bản nháp, đề xuất, lịch sử và Markdown.

## Khung ghi chú

1. Đặt con trỏ vào đoạn văn.
2. Trong **Loại khối**, chọn một khung: **Ghi chú**, **Mẹo**, **Cảnh báo** hoặc **Nguy hiểm**.

Trong Markdown, khung là một trích dẫn bắt đầu bằng `[!NOTE]`, `[!TIP]`, `[!WARNING]` hoặc `[!CAUTION]`.

## Mục thu gọn được

1. Đặt con trỏ vào một tiêu đề.
2. Trong ô **Thu gọn mục** cạnh **Loại khối**, chọn lúc đầu mở hay lúc đầu đóng.

- Mũi tên trước tiêu đề đóng hoặc mở mọi thứ cho tới tiêu đề cùng cấp hoặc cao hơn. Chỉ bạn thấy thay đổi đó; lần mở trang sau lại theo trạng thái đã lưu.
- Liên kết, mục lục và bình luận tự mở mục chứa nội dung cần tới. Tìm trong trang của trình duyệt cũng vậy, nếu trình duyệt có hỗ trợ.
- Bản in và bản PDF luôn hiện đủ nội dung.

## Khối mã

- Gõ ba dấu `` ` `` ở đầu dòng để tạo khối mã, rồi chọn ngôn ngữ ở góc trên của khối để tô màu.
- **Chép** lấy toàn bộ mã trong khối.
- Trình duyệt cũ hiện mã không màu; nội dung vẫn như nhau.

## Sơ đồ

Chọn ngôn ngữ **Sơ đồ (Mermaid)** rồi gõ sơ đồ. Hình hiện ngay bên dưới. Ví dụ:

```
flowchart LR
A[Viết] --> B{Duyệt?}
B -->|Có| C[Xuất bản]
```

Artifold vẽ được flowchart, sequenceDiagram, erDiagram và classDiagram, tối đa 200 nút và 300 liên kết.

## Công thức

Chọn ngôn ngữ **Công thức (LaTeX)** rồi gõ công thức, ví dụ `\frac{a}{b}`. Mỗi công thức dài tối đa 4000 ký tự và không nhận lệnh tự định nghĩa.

Muốn viết nhiều dòng, hãy đặt chúng trong `\begin{aligned}` và `\end{aligned}`, cách nhau bằng `\\`. Ở chỗ khác, `\\` không xuống dòng và khối sẽ nhắc bạn.

## Khi có lỗi

Khối hiện lời báo và giữ nguyên mã nguồn để bạn sửa. Người xem bấm **Mã nguồn** để xem mã của một sơ đồ hoặc công thức. Bản xem khi mất mạng chỉ có mã nguồn.

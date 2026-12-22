# Tự động hoá

Đặt quy tắc “khi … thì …” để Artifold làm thay việc lặp đi lặp lại.

## Tạo quy tắc

1. Mở **Cài đặt** và bấm **Tự động hoá**.
2. Nhập **Tên quy tắc** và chọn trang hoặc không gian ở **Áp dụng cho**.
3. Chọn **Sự kiện**, ví dụ **Có câu trả lời biểu mẫu**, **Thẻ đổi cột** hoặc **Theo lịch**.
4. Thêm điều kiện nếu cần.
5. Chọn **Hành động**, ví dụ **Tạo thẻ việc**, **Thông báo cho người** hoặc **Thêm dòng vào bảng tính**.
6. Bấm **Tạo quy tắc**.

Ô chữ có thể chèn giá trị của sự kiện, ví dụ `{{page_title}}`, `{{actor_name}}` hoặc `{{answer_1}}`.

## Kiểm tra quy tắc

Mở quy tắc và xem **Nhật ký chạy**, giữ trong 30 ngày.

## Cần biết

- Quy tắc chạy dưới tên bạn. Nếu bạn mất quyền, quy tắc tự tạm dừng.
- Thay đổi do quy tắc tạo ra không kích hoạt quy tắc khác.
- Mỗi quy tắc chạy tối đa 50 lần mỗi giờ.
- Quy tắc do Claude hoặc khoá API tạo vẫn chạy sau khi bạn thu hồi khoá. Hãy xoá quy tắc nếu không cần nữa.

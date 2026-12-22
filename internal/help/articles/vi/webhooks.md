# Webhook

Nối Artifold với hệ thống khác. Mở **Cài đặt** và bấm **Quản lý webhook và lịch**.

## Nhận dữ liệu từ bên ngoài

1. Ở **Webhook nhận**, chọn **Trang đích** là một bảng tính hoặc bảng việc.
2. Ghép các cột hoặc trường của thẻ với trường trong JSON, ví dụ `A = order.id`.
3. Bấm **Tạo webhook nhận** và chép địa chỉ ngay, vì địa chỉ chỉ hiện một lần.
4. Cho hệ thống kia gửi POST với nội dung JSON tối đa 64 KB tới địa chỉ đó.

Ai có địa chỉ đều ghi được vào trang. Nếu lộ, bấm **Đổi địa chỉ**.

## Gửi sự kiện ra ngoài

1. Ở **Webhook gửi**, nhập **Địa chỉ nhận (https)**.
2. Chọn một trang hoặc một không gian, rồi đánh dấu các sự kiện.
3. Bấm **Tạo webhook gửi** và chép khoá ký.

Mỗi yêu cầu có chữ ký để bên nhận kiểm tra. Nội dung chỉ gồm mã, tiêu đề và đường dẫn. Bấm **Nhật ký** để xem các lần gửi.

## Claude và khoá API

Tạo webhook và đổi địa chỉ chỉ làm được khi bạn đăng nhập trên web. Claude và khoá API chỉ xem, bật lại và xoá được.

# Cơ sở dữ liệu

Một bảng có cột theo kiểu dữ liệu, nhiều cách xem, và mỗi dòng mở ra thành một trang.

## Thêm cột và dòng

1. Bấm **+ Thuộc tính**, nhập **Tên thuộc tính** và chọn **Loại thuộc tính**: chữ, số, ngày, người, chọn một, quan hệ…
2. Bấm **+ Dòng** để thêm dòng, rồi bấm vào ô để điền. Số gõ kiểu Việt Nam: `1.500` là một nghìn năm trăm, `1,5` là một phẩy năm.
3. Mở dòng để viết **Nội dung** dài và bình luận.

## Nối hai cơ sở dữ liệu

Tạo thuộc tính loại **Quan hệ** và dán liên kết cơ sở dữ liệu đích. Sau đó tạo thuộc tính **Tổng hợp** để đếm, cộng hoặc lấy trung bình từ các dòng liên kết.

## Tạo chế độ xem

1. Bấm dấu + cạnh các chế độ xem (**Thêm chế độ xem**) và chọn bảng, Kanban, lịch, thư viện hoặc dòng thời gian.
2. Bật **Chỉ mình tôi thấy** nếu không muốn chia sẻ chế độ xem này.
3. Dùng **Lọc & sắp xếp** để chọn dòng và cột hiện ra.

Ô **Tìm trong bảng** tìm ở mọi cột đang hiện.

## Nhập và tải về

Bấm **Nhập CSV** để thêm dòng từ tệp ngăn cách bằng dấu phẩy, dấu chấm phẩy hoặc tab. Mỗi lần nhập tối đa 2.000 dòng và 100 cột; Artifold báo khi tệp dài hơn.

- Ngày nhận cả `25/12/2026` và `2026-12-25`.
- Cột mới có số 0 ở đầu, như số điện thoại, hoặc có số dài hơn 15 chữ số được giữ là chữ.
- Cột mới có số không rõ là nghìn hay thập phân, như `1,500` hoặc `1.250` cạnh `2.375`, cũng được giữ là chữ. Nếu mọi số trong cột đều có đúng ba chữ số sau dấu chấm và tận cùng bằng 0, như `1.500` và `2.250`, Artifold hiểu là hàng nghìn.
- Ô không hợp kiểu của cột thì để trống, và Artifold báo có bao nhiêu ô như vậy. Cột người và cột quan hệ không nhập được từ CSV.

Để tải về, bấm **Tải về** phía trên trang rồi chọn **Tải .csv** hoặc **Tải .xlsx**.

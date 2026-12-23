# Kiểm tra bản sao lưu

Sau mỗi lần sao lưu, máy chủ khôi phục thử bản mới nhất vào một thư mục tạm rồi xoá thư mục đó. Dữ liệu đang dùng không bị thay đổi.

## Xem kết quả

Bấm **Tình trạng** trên thanh đầu trang rồi tìm mục **Kiểm tra bản sao lưu**. Ở đây có kết quả, thời điểm, dung lượng và thời gian kiểm tra.

- **Tốt**: đọc được hết bản sao lưu, cơ sở dữ liệu không hỏng, phiên bản máy chủ hiện tại mở được, và mọi phiên bản cùng tệp đính kèm có đủ tệp.
- **Hỏng**: không khôi phục đủ được từ bản này. Dòng bên cạnh cho biết lý do.
- **Quá cũ**: lần sao lưu hằng ngày lúc 03:00 giờ máy chủ không tạo ra bản mới.
- **Chưa kiểm tra được**: chưa có bản sao lưu, ổ đĩa không đủ chỗ hoặc máy chủ gặp lỗi. Bản sao lưu chưa chắc bị hỏng, và kết quả lần trước vẫn được giữ.

## Kiểm tra ngay

Bấm **Kiểm tra ngay**. Bạn có thể rời trang; kết quả được lưu lại.

## Khi có cảnh báo

Quản trị viên thấy cảnh báo ở đầu các trang quản lý. Cảnh báo tự mất khi một bản sao lưu mới hơn qua được kiểm tra, hoặc khi đã có bản sao lưu đúng lịch.

1. Xem nhật ký máy chủ để biết lỗi cụ thể.
2. Kiểm tra ổ đĩa còn trống.
3. Giữ lại bản sao lưu tốt gần nhất ở nơi khác, vì máy chủ chỉ giữ 14 bản mới nhất.

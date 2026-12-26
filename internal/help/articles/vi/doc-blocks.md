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

## Bình chọn

1. Bấm nút **Chèn bình chọn** trên thanh công cụ, hoặc đặt con trỏ vào một dòng rồi chọn **Bình chọn** trong **Loại khối**.
2. Viết câu hỏi và 2 đến 10 lựa chọn, rồi bấm **Lưu**.

- Ai đăng nhập và xem được trang đều bỏ phiếu được, kể cả khi trang đã chốt. Mỗi người có một phiếu; họ đổi hoặc rút phiếu cho tới khi bình chọn đóng.
- Bạn chọn lúc hiện kết quả: ngay từ đầu, sau khi người xem bỏ phiếu, hoặc sau khi đóng. Trước lúc đó không ai thấy con số nào, kể cả bạn và số người đã bỏ phiếu.
- Người xem qua link công khai và site chỉ thấy câu hỏi và các lựa chọn. Họ thấy số phiếu khi bạn bật mục đó và kết quả hiện ngay từ đầu, hoặc bình chọn đã đóng. Họ không bao giờ thấy tên và không bỏ phiếu được.
- Phiếu chỉ được tính cho đúng bình chọn mà người đó đã thấy. Nếu bình chọn vừa thay đổi, Artifold hiện bản mới và mời họ xem lại; những lựa chọn không đổi vẫn được giữ, trừ khi bình chọn ẩn danh chuyển thành hiện tên: khi đó họ phải chọn lại.
- Bản sao của trang và trang tạo từ mẫu bắt đầu không có phiếu nào. Xoá khối rồi hoàn tác thì phiếu vẫn còn.

### Sửa bình chọn đã có phiếu

Từ phiếu đầu tiên, bạn giữ được phiếu khi:

- Sửa chữ của câu hỏi hoặc lựa chọn. Mọi người sẽ thấy dòng “Đã sửa sau khi có phiếu”. Một lựa chọn không nhận được chữ mà lựa chọn khác từng có.
- Hiện kết quả muộn hơn hoặc cho ít người hơn, bật ẩn danh, hoặc cho chọn nhiều.
- Lùi giờ đóng, hoặc bấm **Đóng ngay**. Nếu kết quả hiện ngay từ đầu, bạn cũng đặt được giờ đóng khi trước đó chưa có. Đóng rồi thì không mở lại được.

Mọi thay đổi khác đều phải xoá mọi phiếu; Artifold hỏi trước rồi xoá và lưu cùng một lúc. Sau đó mọi người thấy ngày phiếu được xoá, cho tới khi có phiếu mới và ít nhất trong một tuần. Công cụ AI cũng theo quy tắc này. Nhật ký ghi ai đã đóng bình chọn hoặc xoá phiếu.

Khi bạn khôi phục bản lưu, Artifold khôi phục phần còn lại, giữ nguyên bình chọn đã có phiếu và ghi tên nó. Nếu bình chọn đó đã bị xoá mà bản lưu có nó, nó trở lại đúng như người bỏ phiếu đã thấy. Khi xuất bản bản nháp, bạn chọn giữ bình chọn hiện tại rồi xuất bản phần còn lại.

### Ẩn danh nghĩa là gì

Khi bật **Ẩn danh: không hiện ai chọn gì**, Artifold không cho ai xem ai chọn gì: tác giả, quản trị viên, API, nhật ký và bản xuất đều không có. Khi đã có phiếu ẩn danh, muốn bỏ ẩn danh thì phải xoá mọi phiếu.

Có ba điều Artifold không giấu được:

- Để mỗi người chỉ có một phiếu, máy chủ lưu mã người dùng cạnh lựa chọn, không lưu giờ bỏ phiếu. Người đọc được tệp cơ sở dữ liệu hoặc bản sao lưu của nó sẽ thấy ai chọn gì.
- Người khác có thể đoán ra khi ít người bỏ phiếu, khi mọi người chọn giống nhau, hoặc khi họ so con số trước và sau lúc bạn mở trang. Điều cuối đúng với cả bình chọn đông người.
- Người sửa được trang biết bình chọn đã có phiếu hay chưa, kể cả khi kết quả chưa hiện. Dòng báo đã sửa hoặc đã xoá phiếu cũng cho người xem biết điều đó.

Phiếu đã xoá có thể còn trong các bản sao lưu, và trong tệp cơ sở dữ liệu thêm một thời gian.

### Bình chọn trong Markdown

```
> [!POLL multiple anonymous results=closed closes=2026-12-30T17:00:00Z]
> Họp vào ngày nào?
> - Thứ 2
> - Thứ 3
```

Các từ sau `POLL` đều có thể bỏ: `multiple` cho chọn nhiều, `anonymous` là ẩn danh, `results=now` hoặc `results=closed` là lúc hiện kết quả, `public` cho người xem công khai thấy kết quả, `closes=` là giờ đóng.

## Khi có lỗi

Khối hiện lời báo và giữ nguyên mã nguồn để bạn sửa. Người xem bấm **Mã nguồn** để xem mã của một sơ đồ hoặc công thức. Bản xem khi mất mạng chỉ có mã nguồn.

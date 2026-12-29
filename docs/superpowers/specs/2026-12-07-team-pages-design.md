# Team Pages: thiết kế

Ngày: 2026-12-07 · Trạng thái: chờ duyệt

## 1. Mục đích

Một nền tảng tự host trên VPS, thay cho artifact của Claude, dùng cho **team nội bộ**. Người trong team publish các trang HTML (thường do Claude Code tạo ra) rồi share link cho nhau xem và sửa. Claude Code publish trực tiếp lên nền tảng qua MCP server, tương tự cách Claude publish artifact.

Ưu tiên của chủ dự án: **chạy nhẹ và nhanh**, dễ vận hành trên một VPS.

## 2. Mục tiêu

- Đăng nhập bằng Google. Chỉ những email có trong whitelist do admin (chủ dự án) quản lý mới vào được.
- Xem, tạo, sửa, xóa trang trên web. Mỗi trang gồm `index.html`, có thể kèm CSS, JS và ảnh.
- Share trang cho người cụ thể hoặc cả team, với hai quyền: **xem** và **sửa**.
- Mỗi người tự tạo API key, rồi thêm MCP server vào Claude Code để publish và cập nhật trang.
- Lưu lịch sử version. Link của trang không đổi qua các version.

## 3. Ngoài phạm vi bản đầu (chừa chỗ để thêm sau)

- Comment, database cho từng trang, connector, tính năng gọi Claude từ trong trang.
- OAuth cho claude.ai và app chat (bản đầu chỉ hỗ trợ Claude Code, xác thực bằng API key).
- Link công khai ra ngoài cho người không đăng nhập.
- Giao diện xem hoặc khôi phục version cũ (dữ liệu version vẫn được lưu).
- Tool `edit` kiểu tìm-và-thay cho Claude (dự kiến thêm ở v1.1 để Claude khỏi phải gửi lại cả trang).
- Chuyển quyền chủ trang, nhóm người dùng, nhiều admin.

## 4. Không được xảy ra (anti-goals)

- JS trong một trang đọc được phiên đăng nhập, API key hay dữ liệu của trang khác.
- Người ngoài whitelist xem được bất kỳ trang nào qua link app `/a/<id>`, kể cả khi có link. Riêng link nội dung (có token) thì chủ dự án chấp nhận rủi ro nhỏ: ai có link đó xem được trong tối đa 15 phút (xem mục 8.5).
- Claude tự ý mở quyền xem của một trang. Share chỉ làm được trên web, bởi chủ trang.
- Hai người sửa cùng lúc rồi ghi đè version của nhau mà không biết.

## 5. Ràng buộc

- Chạy trên VPS của chủ dự án, phía trước là Caddy, HTTPS tự động.
- Dùng hai origin, đặt trong cấu hình:
  - `APP_ORIGIN = https://app.example.com`: app, API, `/mcp`. Chủ dự án đã chốt.
  - `CONTENT_ORIGIN = https://content.example.com`: chỉ phục vụ nội dung trang. *(Tên do Claude đề xuất.)*
- Hai origin **cùng site** (`example.com`). Vì vậy bắt buộc:
  - Cookie phiên dùng tiền tố `__Host-` (không có `Domain`, `Path=/`, `Secure`). Trang nội dung không ghi đè được cookie này.
  - Mọi response từ `CONTENT_ORIGIN` có header `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads`. Như vậy nội dung luôn chạy ở origin trống, kể cả khi mở toàn màn hình ngoài iframe, nên không đọc hay ghi được cookie của `*.example.com`.
  - `CONTENT_ORIGIN` không bao giờ đặt cookie.
  - Các API của app kiểm tra `Origin` hoặc `Sec-Fetch-Site` trên request ghi, ngoài CSRF token.
  - Nếu sau này mua một domain riêng cho nội dung thì chỉ cần đổi `CONTENT_ORIGIN`.
- Mọi giá trị cấu hình (domain, Google client ID và secret, email admin, khóa ký, thư mục dữ liệu) đọc từ biến môi trường hoặc file env, không hardcode.
- Quy mô: vài chục người dùng, vài nghìn trang.

## 6. Các cách đã cân nhắc

| Cách | Đánh đổi | Kết quả |
|---|---|---|
| **Go, một binary, SQLite, `html/template` + htmx** | Rất nhẹ (khoảng 20–50MB RAM), deploy chỉ cần copy một file, không có bước build FE. Giao diện đơn giản hơn SPA. | **Chọn** |
| Go BE + React SPA (shadcn/ui) | Component đẹp có sẵn, nhưng phải build Node, bundle nặng hơn, kéo theo hàng trăm gói npm (rủi ro supply chain) và thêm một lớp JSON API phải bảo vệ. | Bỏ, vì yêu cầu nhẹ, nhanh và an toàn |
| Go BE + Svelte | Bundle nhỏ, nhưng vẫn phải build Node. | Bỏ, htmx đủ dùng |
| Node/TypeScript (Hono + MCP TS SDK) | SDK MCP lâu đời nhất, nhưng thêm runtime Node và `node_modules`. | Bỏ |
| Spring Boot + Postgres | Quen thuộc, nhưng 300–500MB RAM, nhiều boilerplate. | Bỏ |
| Rust (axum + rmcp) | RAM thấp hơn khoảng 30MB nhưng làm lâu gấp 2–3 lần. Tải chủ yếu là đọc ổn đĩa và mạng nên không nhanh hơn rõ rệt. | Chủ dự án quyết định giữ Go |

## 7. Những điểm chủ dự án đã quyết định

- Người dùng là team nội bộ, mục đích là share trang cho nhau.
- Đăng nhập bằng Google. Email phải nằm trong whitelist do chủ dự án quản lý, whitelist theo từng email chứ không theo domain.
- Bản đầu chỉ hỗ trợ Claude Code (API key trong header), chưa làm OAuth cho claude.ai.
- BE viết bằng Go. FE phải nhẹ, nhanh, đẹp và an toàn, gồm: danh sách, CRUD, set quyền, share. FE dùng htmx + Tailwind + Alpine render từ server, không dùng SPA.
- Có hai quyền: **xem** và **sửa**.
- Tool MCP: `publish`, `update`, `list`, `read`. Không có tool share. Trang mới luôn ở chế độ riêng tư.

## 8. Thiết kế

### 8.1 Kiến trúc

```
Claude Code ──(HTTP MCP, Bearer key)──┐
Trình duyệt ──(cookie phiên)──────────┤
                                      ▼
            Caddy (TLS) ── APP_ORIGIN ──────► binary Go ──► SQLite (data/app.db)
                        └─ CONTENT_ORIGIN ──►  (cùng binary) ──► data/pages/<page>/<version>/...
```

Chỉ có một process Go. Process này nhận diện request theo header `Host`:
- Request tới `APP_ORIGIN`: trả UI, `/api`, `/mcp`.
- Request tới `CONTENT_ORIGIN`: chỉ trả file trang, sau khi kiểm tra token trong đường dẫn.

### 8.2 Đăng nhập và whitelist

- Dùng Google OIDC (authorization code, có `state`, `nonce` và PKCE). Server kiểm tra ID token và yêu cầu `email_verified = true`.
- Email được chuẩn hóa về chữ thường rồi so với bảng whitelist. `ADMIN_EMAIL` luôn được phép vào và là admin duy nhất.
- Phiên đăng nhập lưu phía server, trong DB chỉ giữ hash của token. Cookie đặt `HttpOnly; Secure; SameSite=Lax`, chỉ cho `APP_ORIGIN`.
- Mọi request POST, PUT, DELETE từ UI phải kèm CSRF token.
- Khi admin xóa một email khỏi whitelist: xóa mọi phiên của người đó và **thu hồi vĩnh viễn** mọi API key của họ (ghi `revoked_at`). Nếu email được thêm lại thì người đó phải tạo key mới, để key cũ lỡ bị lộ không tự hoạt động lại. Các trang của họ được giữ nguyên (xem mục 9). *(Quyết định của Claude.)*

### 8.3 Mô hình dữ liệu (SQLite)

- `allowed_emails(email PK, added_at)`
- `users(id, email UNIQUE, name, avatar_url, created_at, last_login_at)`: tạo ở lần đăng nhập đầu tiên.
- `sessions(token_hash PK, user_id, expires_at, created_at)`
- `api_keys(id, user_id, name, prefix, key_hash, created_at, last_used_at, revoked_at)`
- `pages(id UUID, owner_id, title, team_access NULL|'view'|'edit', current_version, created_at, updated_at, deleted_at)`
- `page_shares(page_id, email, role 'view'|'edit', PK(page_id, email))`: share theo email, nên share được cả cho người trong whitelist chưa đăng nhập lần nào.
- `page_versions(page_id, version INT, created_by, created_at, size_bytes, PK(page_id, version))`

File của mỗi version là một bản đầy đủ, lưu tại `data/pages/<page_id>/<version>/<path>`. Version đã ghi thì không bị sửa nữa.

### 8.4 Quyền

Quyền của một người trên một trang là mức cao nhất trong ba nguồn: chủ trang, `page_shares` theo email của họ, và `team_access`.

| Hành động | xem | sửa | chủ trang | admin |
|---|---|---|---|---|
| Xem trang, đọc qua MCP `read` | ✓ | ✓ | ✓ | |
| Đăng version mới (web, `update`), đổi tên | | ✓ | ✓ | |
| Share, đổi quyền, đổi `team_access` | | | ✓ | |
| Xóa (vào thùng rác), khôi phục | | | ✓ | |
| Quản lý whitelist | | | | ✓ |

Admin không tự động xem được trang của người khác.

### 8.5 Phục vụ nội dung an toàn

- Link share của trang là `APP_ORIGIN/a/<id>`, với `id` là UUID ngẫu nhiên. Link luôn bắt đăng nhập và kiểm tra quyền, và giữ nguyên qua mọi version. Trang gồm khung app (tên trang, chủ trang, nút Share) và một `<iframe>`. *(Chủ dự án đã chốt.)*
- iframe trỏ tới `CONTENT_ORIGIN/t/<token>/index.html`. Token chứa `page_id`, `version`, thời điểm hết hạn và chữ ký HMAC. Token đặt trong đường dẫn để các asset dùng đường dẫn tương đối (`style.css`, `img/a.png`) cũng mang theo token.
- **Token sống 15 phút.** Token không gắn với người xem: ai có link nội dung đều xem được tới khi token hết hạn. Chủ dự án chấp nhận rủi ro này (cách A). Mở lại `/a/<id>` thì được cấp token mới. Khi token hết hạn, khung app tự cấp token mới cho iframe (gợi ý: làm mới khi tab được focus lại sau thời gian hết hạn). *(Đổi ngày 2026-12-29: trang HTML đang mở tải được tệp của chính nó thêm 12 giờ sau khi token hết hạn, mỗi yêu cầu kiểm tra lại phiên đăng nhập và quyền xem, hoặc liên kết công khai; khung không tự tải lại nữa mà báo khi có phiên bản mới. Dữ liệu trực tiếp `_data` và việc mở thẳng địa chỉ nội dung ở thẻ riêng vẫn dừng sau 15 phút; trang có nguồn dữ liệu vẫn tự tải lại khi quay lại thẻ.)*
- Response từ `CONTENT_ORIGIN` có `Referrer-Policy: no-referrer`, để token không lọt sang CDN hay site mà trang tải tài nguyên.
- iframe dùng `sandbox="allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"`, **không** có `allow-same-origin`. Nội dung chạy ở origin trống, không đọc được cookie hay dữ liệu của trang khác. Hệ quả: trang không dùng được `localStorage`. Điều này cần ghi rõ trong hướng dẫn.
- Response từ `CONTENT_ORIGIN` có `Content-Security-Policy: sandbox ...` (không có `frame-ancestors`: trang sandbox có origin mờ nên mọi giá trị đều chặn iframe lồng nhau; đổi ngày 2026-12-07) và `X-Content-Type-Options: nosniff`. Content-Type xác định theo đuôi file.
- Có nút "Mở toàn màn hình": mở link nội dung có token ở tab mới.

### 8.6 MCP server (cho Claude Code)

- Dùng SDK MCP chính thức cho Go (`github.com/modelcontextprotocol/go-sdk`), transport streamable HTTP tại `APP_ORIGIN/mcp`.
- Xác thực bằng `Authorization: Bearer <api_key>`. Server tìm key theo prefix, so hash, kiểm tra key chưa bị thu hồi và email chủ key vẫn còn trong whitelist.
- Lệnh thêm vào Claude Code, hiện sẵn trên trang API keys:
  `claude mcp add --transport http pages https://<APP_ORIGIN>/mcp --header "Authorization: Bearer <key>"`
- Các tool:
  - `publish(title, files[])`: tạo trang mới ở chế độ riêng tư, version 1. Trả về `{id, version, url}`.
  - `update(id, base_version, files[], title?)`: cần quyền sửa. Tạo version mới gồm đầy đủ bộ file. Nếu `base_version` khác version hiện tại thì báo lỗi xung đột, kèm version hiện tại để Claude đọc lại rồi thử lại.
  - `list(query?)`: các trang người dùng xem được, kèm quyền, version và ngày sửa.
  - `read(id, version?)`: trả file dạng text nguyên văn. File nhị phân chỉ liệt kê tên và kích thước.
  - Mỗi phần tử của `files[]` có dạng `{path, content, encoding: "utf8"|"base64"}`.
- Mô tả của các tool phải nói rõ: trang mới luôn riêng tư, share làm trên web, trang không dùng được `localStorage`.

### 8.7 Giao diện (`html/template` + htmx + Tailwind + Alpine, nhúng bằng `embed`)

Chủ dự án muốn **giao diện quản lý đẹp**, ngang một app hiện đại, nhưng vẫn nhẹ và an toàn.

- **CSS:** Tailwind, build bằng CLI standalone (không cần Node). File CSS sau khi build được commit hoặc tạo lúc build, rồi nhúng vào binary.
- **JS:** htmx và Alpine.js (dùng **bản CSP** của Alpine). Khóa phiên bản, lưu file vào repo, không tải từ CDN. Đặt `htmx.config.allowEval = false`.
- **CSP cho `APP_ORIGIN`:** `default-src 'self'`, không có `unsafe-inline` hay `unsafe-eval` cho script, `frame-src <CONTENT_ORIGIN>`.
- **Bộ component thống nhất:** card trang, dialog, dropdown, toast, bảng, empty state, skeleton khi đang tải, **dark mode**, chuyển cảnh bằng `hx-boost` và View Transitions. Phong cách gọn, hiện đại. Chi tiết hình ảnh để người làm quyết định, có thể đưa mockup cho chủ dự án duyệt trước.
- Dữ liệu người dùng nhập (tên trang, email) chỉ được hiển thị qua template có escape, không bao giờ chèn thẳng vào thuộc tính `hx-*`.

- **Đăng nhập:** chỉ có nút "Đăng nhập bằng Google". Email ngoài whitelist thấy thông báo chưa được cấp quyền.
- **Danh sách:** các tab "Của tôi", "Được share", "Cả team", "Thùng rác". Có ô tìm theo tên (htmx, có debounce) và sắp theo ngày sửa. Mỗi dòng hiện tên, chủ trang, quyền của mình và ngày sửa.
- **Tạo trang:** upload một file HTML, nhiều file, hoặc cả thư mục (`webkitdirectory`). Bắt buộc có `index.html` ở thư mục gốc.
- **Xem trang:** gồm khung app, iframe, các nút Share (chủ trang), Upload version mới và Đổi tên (người có quyền sửa), Xóa (chủ trang), Mở toàn màn hình.
- **Dialog share:**
  - Danh sách người được share kèm quyền xem hoặc sửa, đổi hoặc gỡ được.
  - Ô thêm email, gợi ý từ whitelist.
  - Mục "Cả team": tắt, xem, hoặc sửa.
  - Nút copy link.
- **API keys:** tạo key có đặt tên (key chỉ hiện một lần), xem danh sách kèm prefix và lần dùng cuối, thu hồi key, copy lệnh `claude mcp add`.
- **Admin:** thêm và xóa email trong whitelist.

### 8.8 Giới hạn và kiểm tra đầu vào

- Đường dẫn file phải là đường dẫn tương đối, không có `..`, không bắt đầu bằng `/`, không có ký tự điều khiển.
- Giới hạn gợi ý, đặt trong cấu hình: 10MB mỗi file, 30MB và 200 file mỗi version. Áp dụng cho cả upload trên web lẫn MCP.
- Tên trang: không được rỗng, tối đa 200 ký tự.
- HTML trong UI được escape (`html/template` tự làm việc này).

### 8.9 Triển khai

- Build: `go build` ra một binary Linux.
- Chạy bằng systemd unit, đọc file env, dữ liệu nằm trong `DATA_DIR`.
- Caddyfile reverse proxy cả hai domain về binary.
- Backup: dùng `sqlite3 .backup` (hoặc `VACUUM INTO`) cho DB, cộng rsync thư mục `data/pages`. Ghi cách làm trong README.
- SQLite chạy ở chế độ WAL.

### 8.10 Kiểm thử

Viết test bằng Go theo kiểu table-driven cho:
- tính quyền,
- ký và kiểm tra token nội dung,
- kiểm tra đường dẫn file,
- kiểm tra whitelist và thu hồi phiên hoặc key,
- xung đột `base_version`.

Thêm test HTTP bằng `httptest` cho các luồng chính: publish → xem → share → update, và người không có quyền bị từ chối.

## 9. Để người làm quyết định

- Cấu trúc package, thư viện router (gợi ý dùng `net/http` của Go 1.22+), driver SQLite (gợi ý `modernc.org/sqlite`, không cần CGO), thư viện OIDC.
- Thời hạn phiên đăng nhập.
- Hình ảnh cụ thể của giao diện (màu, font, bố cục), trong khung ở mục 8.7.
- Khi xóa email khỏi whitelist, trang của người đó vẫn giữ nguyên và người có quyền vẫn xem được. Admin chuyển quyền chủ trang thì để làm sau.
- Thùng rác tự xóa hẳn sau bao lâu (gợi ý 30 ngày) và có dọn version cũ hay không.

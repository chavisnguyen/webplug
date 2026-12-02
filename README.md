# webplug

Khung cắm connector cho các website cần đăng nhập (Slack, WhatsApp, ...). Giữ một phiên trình duyệt thật
(Camoufox) cho mỗi tài khoản và phục vụ mỗi tài khoản thành một MCP server tại `/mcp/<tài khoản>`.

```
make run            # http://127.0.0.1:3030 , bấm "+ Thêm tài khoản" rồi đăng nhập trong cửa sổ vừa mở
make test
make web            # chỉ khi sửa giao diện (web/dist được commit sẵn, `go build` không cần Node)
```

## Cấu trúc

```
cmd/webplug/          nối các phần lại với nhau (danh sách connector nằm ở đây)
plug/                 hợp đồng công khai: Connector, Session, Tool — connector chỉ phụ thuộc gói này
internal/browser/     interface Launcher/Page; bản Camoufox; browsertest/ là trình duyệt giả cho test
internal/account/     Account (+Guard: giới hạn tốc độ, cầu dao), Registry, interface Store
internal/mcp/         máy chủ MCP dùng chung (connector chỉ đưa tool, không viết máy chủ)
internal/api/         HTTP: trang quản lý, /v1, /mcp/<tài khoản>
connectors/slack/     connector Slack
web/                  giao diện React (Vite+), build ra web/dist rồi nhúng vào binary
```

Phụ thuộc đi một chiều: `cmd → api → account → browser`, `connectors → plug`. `account` chỉ biết `browser.Launcher`
và `Store` ở dạng interface nên test được mà không cần trình duyệt hay đĩa thật.

## Thêm connector

1. Tạo `connectors/<tên>/` cài `plug.Connector` (4 hàm khai báo + `Tools(plug.Session)`).
2. Thêm một dòng vào `connectors()` trong `cmd/webplug/main.go`.

Connector gọi web qua `plug.Session` (`Eval`, `Fetch`): chạy trong trang của trình duyệt đã đăng nhập, đi qua
Guard của tài khoản. Không retry; gặp 401/403 hoặc chuỗi trong `TripBody()` thì cầu dao nhảy, mọi lời gọi sau bị
từ chối cho tới khi người dùng đăng nhập lại hoặc bỏ cảnh báo trên trang quản lý.

## Địa chỉ MCP

- `/mcp/<tài khoản>`: MCP của một tài khoản, tên tool giữ nguyên (`conversations_history`).
- `/mcp`: **một địa chỉ gộp** tool của mọi tài khoản, tên tool có tiền tố (`slack-mm__conversations_history`).
- `/mcp?accounts=slack-mm,slack-sun`: chỉ gộp những tài khoản đã chọn (tên lạ thì 404).

## Bảo mật

Chỉ nghe loopback. `/v1` cần token (`~/.webplug/token`); trang quản lý tự nhận token khi mở từ `127.0.0.1`/`localhost`.
`/mcp/*` không cần token nhưng chỉ nhận `Host` loopback và `Content-Type: application/json`.

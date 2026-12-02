.PHONY: build web web-dev run test token

# web/dist được commit sẵn, nên `go build` không cần Node. Chỉ chạy `make web` khi sửa giao diện.
build:
	go build -o webplug ./cmd/webplug

web:
	cd web && vp install && vp build

# sửa giao diện có hot reload: chạy `make run` ở terminal khác, mở http://localhost:5173
web-dev:
	cd web && vp dev

run: build
	./webplug

test:
	go test ./...

# in token (chỉ cần khi gọi API /v1 bằng tay; trang web tự nhận token)
token:
	@cat ~/.webplug/token

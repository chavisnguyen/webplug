.PHONY: build run test token

build:
	go build -o browserd .

run: build
	./browserd

test:
	go test ./...

# in token để dán vào trang quản lý http://127.0.0.1:3030/
token:
	@cat ~/.browserd/token

.PHONY: build setup web web-dev run test token export import

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# web/dist is committed, so `go build` needs no Node. Run `make web` only after changing the UI.
build:
	go build -ldflags "-s -w -X main.version=$(VERSION)" -o webplug ./cmd/webplug

setup: build
	./webplug setup

web:
	cd web && vp install && vp build

# UI with hot reload: run `make run` in another terminal, then open http://localhost:5173
web-dev:
	cd web && vp dev

run: build
	./webplug

test:
	go test ./...

# print the token (only needed to call /v1 by hand; the web page picks it up itself)
token:
	@cat ~/.webplug/token

# needs a running webplug (make run); the file holds logged-in sessions, treat it like a password
# usage: make export [FILE=sessions.json] / make import FILE=sessions.json
export: build
	./webplug export $(FILE)

import: build
	./webplug import $(FILE)

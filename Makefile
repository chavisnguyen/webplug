.PHONY: build web web-dev run test token camoufox export import

# web/dist is committed, so `go build` needs no Node. Run `make web` only after changing the UI.
build:
	go build -o webplug ./cmd/webplug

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

# download Camoufox (macOS) and drop its slow-to-load bundled fonts; see README
camoufox:
	sh scripts/install-camoufox.sh

# needs a running webplug (make run); the file holds logged-in sessions, treat it like a password
# usage: make export [FILE=sessions.json] / make import FILE=sessions.json
export: build
	./webplug export $(FILE)

import: build
	./webplug import $(FILE)

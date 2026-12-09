.PHONY: build server client run dev clean front admin test lint

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS  = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

# Build both distributable artifacts. The client is pure Go and does not need
# frontend assets or SQLite headers. The server embeds the built SPAs.
build: client server

client:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o fenfa ./cmd/fenfa

server: front admin
	@mkdir -p bin
	CGO_ENABLED=1 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/fenfa-server ./cmd/server

# Build frontend only
front:
	cd web/front && npm ci && npm run build

admin:
	cd web/admin && npm ci && npm run build

run: server
	./bin/fenfa-server

dev:
	go run ./cmd/server

lint:
	@unformatted=$$(gofmt -l cmd internal skills); if [ -n "$$unformatted" ]; then echo "Unformatted Go files:"; echo "$$unformatted"; exit 1; fi
	go vet ./...

test:
	go vet ./...
	go test ./...

clean:
	rm -f fenfa bin/fenfa-server
	rm -rf internal/web/dist

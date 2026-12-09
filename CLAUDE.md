# CLAUDE.md

- Run `make front admin` before `go test ./...` (`internal/web` embeds `internal/web/dist/`).
- Run `go vet ./...` and keep `cmd/fenfa` building with `CGO_ENABLED=0`.

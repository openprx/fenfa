<p align="center">
  <strong>Fenfa</strong> &nbsp;·&nbsp; Self-hosted app distribution platform
</p>

<p align="center">
  <a href="https://github.com/openprx/fenfa/blob/main/LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License"></a>
  <a href="https://github.com/openprx"><img src="https://img.shields.io/badge/org-OpenPRX-8b5cf6" alt="OpenPRX"></a>
</p>

<p align="center">
  <a href="README.zh-CN.md">中文文档</a>
</p>

---

Fenfa (分发, "distribute" in Chinese) is a self-hosted distribution platform for iOS, Android, macOS, Windows, and Linux apps. Upload builds, get install pages with QR codes, and manage releases through a clean admin panel.

Part of the [OpenPRX](https://github.com/openprx) ecosystem — open-source infrastructure for development teams.

## Features

- **Multi-platform** — iOS (IPA), Android (APK), macOS, Windows, Linux
- **Smart upload** — auto-detect app metadata (bundle ID, version, icon) from packages
- **iOS UDID binding** — device registration flow for ad-hoc distribution
- **Product pages** — public download pages with QR codes and platform detection
- **Admin panel** — manage products, variants, releases, devices, and settings
- **S3/R2 storage** — optional S3-compatible object storage (Cloudflare R2, AWS S3, MinIO)
- **Apple Developer API** — auto-register devices to your Apple Developer account
- **Docker server and standalone CLI** — publish multi-platform builds from an Agent or CI host with `fenfa release publish --json`
- **SQLite** — zero external dependencies, data in a single file
- **i18n** — Chinese and English UI

## Quick Start

### Run the server with Docker

Run these commands from the repository root. Supply your own `FENFA_ADMIN_TOKEN` in the environment first. Set `FENFA_UPLOAD_TOKEN` for an upload-only credential and `FENFA_PRIMARY_DOMAIN` to the public HTTPS address when distributing externally.

```bash
docker build -t fenfa-server:local .
docker run -d --name fenfa --restart=unless-stopped \
  -p 127.0.0.1:8000:8000 \
  -e FENFA_ADMIN_TOKEN -e FENFA_UPLOAD_TOKEN -e FENFA_PRIMARY_DOMAIN \
  -v fenfa-data:/data -v fenfa-uploads:/app/uploads \
  fenfa-server:local
```

Open `http://localhost:8000/admin` and sign in with the admin token. Alternatively, populate `auth.admin_tokens` in a copy of the [example configuration](docs/config.example.json) and mount it read-only at `/app/config.json`. Reuse the original data and upload volumes when upgrading an existing installation.

### Install the standalone client

On the Agent or CI host, extract the release archive for the host OS and architecture and place `fenfa` (`fenfa.exe` on Windows) on `PATH`. The tag workflow produces amd64 and arm64 clients for macOS, Linux, and Windows and publishes the server image to the repository's GHCR package.

To build `./fenfa` from source, run `make client` from the repository root with Go 1.25.8 or later. For local server development, `make run` also requires a Vite-compatible Node.js runtime and a C compiler.

## CLI & Agent Skill

The client connects to the server over HTTP and supports JSON output, publish previews, batch uploads, and an embedded Agent Skill.

```bash
# Authenticate against your Fenfa server
printf '%s' "$FENFA_TOKEN" | fenfa auth login --server https://ota.example.com --token-stdin
fenfa doctor --json

# Publish builds across multiple platforms in one command
fenfa release publish \
  --product my-app --product-name "My App" --version 1.4.0 \
  --create-missing --public --json \
  ./dist/MyApp-arm64.dmg ./dist/MyApp-x64.exe ./dist/MyApp.ipa ./dist/MyApp.apk

# Install the embedded Agent Skill (Claude Code / Codex / Cursor / ~/.agents)
fenfa skill install --target agents
fenfa schema   # machine-readable CLI command schema
```

### Publish from a remote Agent over MCP

MCP is disabled by default. Add `-e FENFA_MCP_ENABLED=true` to the Docker command above and set `FENFA_PRIMARY_DOMAIN` to the external distribution URL, for example `https://ota.example.com`. The configuration file option is `server.mcp_enabled`.

In the Agent host, select **Streamable HTTP**, enter `https://ota.example.com/mcp`, and configure `Authorization: Bearer <admin token>` through the host's secret settings. This connection uses a preconfigured admin credential and requires a host that supports custom headers.

1. Call `fenfa_create_product` to create a draft. Call `fenfa_ensure_variant` for each platform and record the variant IDs.
2. On the build host, use an upload token to run `fenfa release upload ./dist/app.dmg --variant <variant-id> --version 1.4.0 --build 42 --json` once per artifact.
3. Call `fenfa_inspect_product` and check every expected version and build. Once ready, call `fenfa_publish_product` to make the product visible and get the install page URL.

## Configuration

See [`docs/config.example.json`](docs/config.example.json) for all options. Routes are defined in [`internal/server/router.go`](internal/server/router.go) and live CLI contracts via `fenfa schema`.

| Key | Description | Default |
|-----|-------------|---------|
| `server.port` | HTTP port | `8000` |
| `server.mcp_enabled` | Enable the remote MCP endpoint | `false` |
| `server.primary_domain` | Public URL for manifests and callbacks | `http://localhost:8000` |
| `server.organization` | Organization name in iOS profiles | `Fenfa Distribution` |
| `server.data_dir` | Database directory | `data` |
| `auth.admin_tokens` | Admin API tokens | Required (config or environment) |
| `auth.upload_tokens` | Upload API tokens | Empty (optional) |

### Environment Variables

Override config values without a file:

| Variable | Description |
|----------|-------------|
| `FENFA_PORT` | HTTP port |
| `FENFA_DATA_DIR` | Database directory |
| `FENFA_PRIMARY_DOMAIN` | Public domain URL |
| `FENFA_MCP_ENABLED` | Enable remote MCP (default `false`) |
| `FENFA_ADMIN_TOKEN` | Admin token |
| `FENFA_UPLOAD_TOKEN` | Upload token |

### Storage

Files are stored locally by default. S3-compatible storage (R2, AWS S3, MinIO) can be configured in admin panel > Settings > Storage.

## Architecture

```
Request → Gin Router → Auth Middleware → Handler → GORM → SQLite
```

```
cmd/fenfa/           Standalone client (`fenfa`)
cmd/server/          Docker server entry point (`fenfa-server`)
internal/cli/        CLI subcommands & multi-platform publisher
internal/client/     HTTP client SDK & profile store
internal/server/     HTTP handlers & routing
internal/store/      Database models (GORM + SQLite)
internal/web/        Embedded frontend (go:embed)
skills/fenfa/        Embedded Agent Skill (`SKILL.md`)
web/front/           Public download page (React + TypeScript + Vite)
web/admin/           Admin panel (React + TypeScript + Vite)
```

## API

Auth via `X-Auth-Token` header. See [`internal/server/router.go`](internal/server/router.go) for all registered routes.

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| GET | `/products/:slug` | — | Product download page |
| GET | `/d/:releaseID` | — | Direct file download |
| POST | `/upload` | upload | Upload a build |
| * | `/admin/api/*` | admin | Admin API |

## Links

- [Documentation](https://docs.openprx.dev/en/fenfa/) — Full documentation (10 languages)
- [Community](https://community.openprx.dev) — OpenPRX community forum

## Contributing

Fenfa is part of [OpenPRX](https://github.com/openprx). Issues and pull requests welcome.

## License

[MIT](LICENSE)

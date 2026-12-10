<p align="center"><strong>Fenfa</strong> &nbsp;·&nbsp; Self-hosted app distribution platform · <a href="README.zh-CN.md">中文文档</a></p>

Fenfa (分发) is a self-hosted multi-platform distribution platform for iOS, Android, macOS, Windows, and Linux apps. Part of [OpenPRX](https://github.com/openprx).

- **Multi-platform**: iOS (IPA + UDID binding + OTA manifest), Android (APK), macOS, Windows, Linux
- **Admin & Public UI**: Embedded React apps (no external runtime), QR install pages, smart package parsing
- **Storage & Integrations**: SQLite (zero external DB), optional S3/R2 storage, Apple Developer API, server-side signing
- **Automation**: Standalone `fenfa` CLI (`fenfa release publish --json`), embedded Agent Skill, optional Streamable HTTP MCP (`/mcp`)

## Quick Start

### Server (Docker)

```bash
docker build -t fenfa-server:local .
docker run -d --name fenfa --restart=unless-stopped -p 127.0.0.1:8000:8000 \
  -e FENFA_ADMIN_TOKEN -e FENFA_UPLOAD_TOKEN -e FENFA_PRIMARY_DOMAIN \
  -v fenfa-data:/data -v fenfa-uploads:/app/uploads fenfa-server:local
```

Open `http://localhost:8000/admin` with your admin token, or mount a configured copy of [`docs/config.example.json`](docs/config.example.json) read-only at `/app/config.json`.

### CLI & Agent Skill

Build `./fenfa` with `make client` (Go 1.25.8+; `make run` also needs Node.js and a C compiler for local server dev):

```bash
printf '%s' "$FENFA_TOKEN" | fenfa auth login --server https://ota.example.com --token-stdin
fenfa doctor --json
fenfa release publish --product my-app --product-name "My App" --version 1.4.0 --create-missing --public --json ./dist/*
fenfa skill install --target agents && fenfa schema
```

### Remote MCP

Set `-e FENFA_MCP_ENABLED=true` (or `server.mcp_enabled`) and `FENFA_PRIMARY_DOMAIN`, then connect Streamable HTTP to `/mcp` with `Authorization: Bearer <admin or personal token>`. Upload tokens cannot use MCP.

- Tools: `fenfa_list_products`, `fenfa_inspect_product`, `fenfa_create_product`, `fenfa_ensure_variant`, `fenfa_update_product`, `fenfa_update_variant`, `fenfa_update_release`, `fenfa_publish_product`, `fenfa_unpublish_product`, `fenfa_delete_product`, `fenfa_delete_variant`, `fenfa_delete_release`; admin tokens also get `fenfa_list_events` and `fenfa_list_devices`. Delete tools require `confirm` to repeat the resource's exact ID.
- Resource `fenfa://skill` (the Agent Skill) and prompt `fenfa_release_workflow`.
- Binaries cannot be uploaded over MCP. Workflow: `fenfa_create_product` → `fenfa_ensure_variant` → `fenfa release upload --variant <id>` → `fenfa_inspect_product` → `fenfa_publish_product` (refused until a published variant has a release).
- MCP accepts only requests addressed to `primary_domain`, `secondary_domains`, or loopback. Reverse proxies must forward the original Host (nginx: `proxy_set_header Host $host;`), otherwise requests get HTTP 403.

### Personal tokens

Admins can issue one token per person (`ffp_...`) and assign products to it. The holder sees and fully controls only those products, plus products they create, across the CLI, REST, and MCP. Settings, devices, events, Apple registration, and token management stay limited to configured admin tokens. The holder can also sign in to the admin console with it and sees only their products, plus the option to create new ones. Sign-in checks only the token's hash. With `FENFA_SECRET_KEY` set, the plaintext is also stored encrypted, and admins can copy it again from the "Tokens" page; without it, the plaintext is shown once, at creation or rotation. Tokens created before this, or without the key, can be copied again after one rotation. Rotating issues a new secret and invalidates the old one at once, keeping the name and products. Manage tokens on the admin "Tokens" page or with `fenfa token create --name <person> --products <slug,...>`, `fenfa token update`, `fenfa token rotate --yes`, and `fenfa token delete --yes`.

### Release webhooks

Admins, and personal tokens for their own products, can attach one webhook to each product under "更新通知" on its admin page: a DingTalk custom bot (action card with a download button per platform, optional "加签" secret; with keyword security use the keyword `新版本`) or a generic JSON endpoint. Uploads are batched: once a product has had no new release for 2 minutes, one message lists every new platform with its version, download or install link, and changelog. Releases on unpublished products or variants are skipped. JSON endpoints receive `{"event":"release.published","product":{id,slug,name,url},"releases":[{id,variant_id,platform,arch,version,build,channel,changelog,size_bytes,sha256,created_at,page_url,download_url}]}`; with a secret, `X-Fenfa-Signature: sha256=<hex HMAC-SHA256(secret, body)>`. The URL and secret are never returned by the API.

## Configuration & Architecture

See [`docs/config.example.json`](docs/config.example.json), [`internal/server/router.go`](internal/server/router.go), and `fenfa schema`. Key env vars: `FENFA_PORT`, `FENFA_DATA_DIR`, `FENFA_PRIMARY_DOMAIN`, `FENFA_MCP_ENABLED`, `FENFA_ADMIN_TOKEN`, `FENFA_UPLOAD_TOKEN`, `FENFA_SIGNING_DIR` (see [`internal/server/handlers/release_signing.go`](internal/server/handlers/release_signing.go)), `FENFA_SECRET_KEY` (32 random bytes in base64, `openssl rand -base64 32`; encrypts signing secrets managed under `/admin/api/signing/secrets`, which take precedence over `FENFA_SIGNING_DIR`; `POST /admin/api/signing/ios-certificate` requests an Apple Distribution certificate with the App Store Connect key from system settings and stores it there, using one of the team's limited certificate slots).

- `cmd/fenfa`, `internal/cli`, `internal/client` — standalone pure-Go CLI & HTTP SDK
- `cmd/server`, `internal/server`, `internal/store`, `internal/web` — Gin server, SQLite/GORM, embedded UI
- `web/front`, `web/admin`, `skills/fenfa` — React/Vite UIs and embedded Agent Skill

## Links & License

- [Documentation](https://docs.openprx.dev/en/fenfa/) · [Community](https://community.openprx.dev) · [MIT](LICENSE)

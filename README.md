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
  -e FENFA_ADMIN_TOKEN -e FENFA_PRIMARY_DOMAIN \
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

Set `-e FENFA_MCP_ENABLED=true` (or `server.mcp_enabled`) and `FENFA_PRIMARY_DOMAIN`, then connect Streamable HTTP to `/mcp` with `Authorization: Bearer <admin or personal token>`.

- Tools: `fenfa_list_products`, `fenfa_inspect_product`, `fenfa_create_product`, `fenfa_ensure_variant`, `fenfa_update_product`, `fenfa_update_variant`, `fenfa_update_release`, `fenfa_publish_product`, `fenfa_unpublish_product`, `fenfa_delete_product`, `fenfa_delete_variant`, `fenfa_delete_release`; admin tokens also get `fenfa_list_events` and `fenfa_list_devices`. Delete tools require `confirm` to repeat the resource's exact ID.
- Resource `fenfa://skill` (the Agent Skill) and prompt `fenfa_release_workflow`.
- Binaries cannot be uploaded over MCP. Workflow: `fenfa_create_product` → `fenfa_ensure_variant` → `fenfa release upload --variant <id>` → `fenfa_inspect_product` → `fenfa_publish_product` (refused until a published variant has a release).
- MCP accepts only requests addressed to `primary_domain`, `secondary_domains`, or loopback. Reverse proxies must forward the original Host (nginx: `proxy_set_header Host $host;`), otherwise requests get HTTP 403.

### Personal tokens

Admins can issue one token per person (`ffp_...`) and assign products to it. The holder sees and fully controls only those products, plus products they create, across the CLI, REST, and MCP. Settings, devices, events, Apple registration, and token management stay limited to configured admin tokens. The holder can also sign in to the admin console with it and sees only their products, plus the option to create new ones. Sign-in checks only the token's hash. With `FENFA_SECRET_KEY` set, the plaintext is also stored encrypted, and admins can copy it again from the "Tokens" page; without it, the plaintext is shown once, at creation or rotation. Tokens created before this, or without the key, can be copied again after one rotation. Rotating issues a new secret and invalidates the old one at once, keeping the name and products. Manage tokens on the admin "Tokens" page or with `fenfa token create --name <person> --products <slug,...>`, `fenfa token update`, `fenfa token rotate --yes`, and `fenfa token delete --yes`.

### Release webhooks

Admins, and personal tokens for their own products, can attach one webhook to each product under "更新通知" on its admin page: a DingTalk custom bot (action card with a download button per platform, optional "加签" secret; with keyword security use the keyword `新版本`) or a generic JSON endpoint. Uploads are batched: once a product has had no new release for 2 minutes, one message lists every new platform with its version, download or install link, and changelog. Releases on unpublished products or variants are skipped. JSON endpoints receive `{"event":"release.published","product":{id,slug,name,url},"releases":[{id,variant_id,platform,arch,version,build,channel,changelog,size_bytes,sha256,created_at,page_url,download_url}]}`; with a secret, `X-Fenfa-Signature: sha256=<hex HMAC-SHA256(secret, body)>`. The URL and secret are never returned by the API.

When a tester registers an iOS device that is not yet registered with Apple, the product's webhook also gets a one-time reminder: a DingTalk card titled "<product> 有新设备待登记" (with keyword security, also add the keyword `新设备`), or `{"event":"device.pending","product":{...},"releases":[],"device":{id,name,model,os_version,admin_url}}`. Once an admin registers devices with Apple, Fenfa re-signs, in the background, the newest release of every iOS variant with server signing whose profile lacks them, so testers can install without a new upload; results show under 分发记录 as 重签 or 重签失败. Re-signing S3-backed builds requires `server.private_s3`. Server signing reuses a stored Ad Hoc profile only while it lists every enabled device of the Apple team; a new profile replaces the older Ad Hoc profiles Fenfa created for that bundle ID in the Apple account.

### macOS notarization

A macOS variant with automatic signing and notarization turned on is signed and notarized on the server. Without it, Fenfa accepts only packages Apple has notarized: each upload is checked with `rcodesign staple`, which looks up the notarization ticket online. A dmg or pkg must itself be signed with Developer ID and notarized (notarizing only the app inside is not enough), and is published stapled; a zip must hold one `.app`, which is checked and published as uploaded. Anything else is refused with `422 NOT_NOTARIZED`. Notarized releases show "已公证" on the install page.

### Install page access

Each product's install page is public by default. Under "访问控制" on its admin page, admins and the product's personal tokens can require a password (stored as a salted PBKDF2 hash) or allow only share links. Share links (`/products/<slug>?s=<token>`) last 1, 7, or 30 days, work in both modes, and can be copied again or revoked. A correct password or link sets an HttpOnly cookie for that product: up to 30 days for a password, no longer than the link for a share link. Changing the password or mode, or revoking the link, ends the access it gave. Without access, the product JSON, downloads, iOS manifests, and device registration answer `403 ACCESS_REQUIRED`; download and manifest links in the product JSON carry a signed `a` parameter valid for 24 hours, because iOS fetches them without cookies. Webhook messages for such products link to the install page instead of direct downloads, and the legacy `/api/apps/:id` API serves public products only. S3 downloads use the configured public object URL by default. Set `server.private_s3` to issue expiring S3 download URLs after the access check. See the [shared office cache setup](docs/shared-lan-cache.zh-CN.md) for automatic LAN routing.

### In-app update check

Apps can ask for their newest release without a token: `GET /api/products/<id or slug>/latest?platform=ios|android|macos|windows|linux` with optional `arch`, `channel` (exact match), and `build` (the running build). It considers published platforms only and picks the highest build, then the newest upload, like the install page. The response is `{"ok":true,"data":{product:{id,slug,name},platform,arch,version,build,channel,changelog,min_os,size_bytes,sha256,created_at,page_url,download_url,update_available}}`; `update_available` (latest build greater than `build`) appears only when `build` is given, and `download_url` only for public products, so apps send people to `page_url` otherwise. No match returns 404.

### Release retention

Under "编辑产品", set "每个平台保留最近 N 个版本" (`retain_releases`, 0 keeps all). After each upload, older releases of that platform variant beyond N are deleted with their installation packages; the new release is always kept. The product page shows the storage used and the release count.

### Backup and restore

Under 系统设置 → "定时备份", enable scheduled backups, the interval (1–168 hours, default 24), and how many copies to keep (default 7); "立即备份" runs one now (`POST /admin/api/backup/run`). Each backup is a consistent SQLite snapshot (`VACUUM INTO`), gzipped and uploaded to the S3/R2 bucket from the settings as `backups/fenfa-<UTC timestamp>.db.gz`; S3 credentials are required even with Local storage. It covers products, releases, devices, tokens, settings, and encrypted signing materials, but not installation package files kept on local disk. The database stores the S3 key and the Apple private key in plaintext, so keep the backup bucket private. To restore:

1. Download the object and run `gunzip fenfa-<timestamp>.db.gz`.
2. Stop the container: `docker stop fenfa`.
3. Replace `fenfa.db` in the `/data` volume with the restored file and delete any `fenfa.db-wal` and `fenfa.db-shm` next to it.
4. Start it again with the same `FENFA_SECRET_KEY` (needed to use the signing materials): `docker start fenfa`.

## Configuration & Architecture

See [`docs/config.example.json`](docs/config.example.json), [`internal/server/router.go`](internal/server/router.go), and `fenfa schema`. Key env vars: `FENFA_PORT`, `FENFA_DATA_DIR`, `FENFA_PRIMARY_DOMAIN`, `FENFA_MCP_ENABLED`, `FENFA_ADMIN_TOKEN`, `FENFA_SIGNING_DIR` (see [`internal/server/handlers/release_signing.go`](internal/server/handlers/release_signing.go)), `FENFA_SECRET_KEY` (32 random bytes in base64, `openssl rand -base64 32`; encrypts signing secrets managed under `/admin/api/signing/secrets`, which take precedence over `FENFA_SIGNING_DIR`; `POST /admin/api/signing/ios-certificate` requests an Apple Distribution certificate with the App Store Connect key from system settings and stores it there, using one of the team's limited certificate slots).

- `cmd/fenfa`, `internal/cli`, `internal/client` — standalone pure-Go CLI & HTTP SDK
- `cmd/server`, `internal/server`, `internal/store`, `internal/web` — Gin server, SQLite/GORM, embedded UI
- `web/front`, `web/admin`, `skills/fenfa` — React/Vite UIs and embedded Agent Skill

## Links & License

- [Documentation](https://docs.openprx.dev/en/fenfa/) · [Community](https://community.openprx.dev) · [MIT](LICENSE)

<p align="center"><strong>Fenfa</strong> &nbsp;·&nbsp; 自托管应用分发平台 · <a href="README.md">English</a></p>

Fenfa（分发）是自托管多平台应用分发平台，支持 iOS、Android、macOS、Windows、Linux。隶属于 [OpenPRX](https://github.com/openprx)。

- **多平台**：iOS（IPA + UDID 绑定 + OTA 清单）、Android（APK）、macOS、Windows、Linux
- **管理后台与公开页**：内嵌 React 前端，支持二维码下载页与安装包智能解析
- **存储与集成**：单文件 SQLite，支持 S3/R2、Apple 开发者 API 与服务端自动签名
- **自动化**：独立 `fenfa` CLI（`fenfa release publish --json`）、内嵌 Agent Skill、可选 Streamable HTTP MCP（`/mcp`）

## 快速开始

### Docker 服务端

```bash
docker build -t fenfa-server:local .
docker run -d --name fenfa --restart=unless-stopped -p 127.0.0.1:8000:8000 \
  -e FENFA_ADMIN_TOKEN -e FENFA_UPLOAD_TOKEN -e FENFA_PRIMARY_DOMAIN \
  -v fenfa-data:/data -v fenfa-uploads:/app/uploads fenfa-server:local
```

访问 `http://localhost:8000/admin` 并输入管理员 Token，或按 [`docs/config.example.json`](docs/config.example.json) 配置后只读挂载到 `/app/config.json`。

### 独立客户端与 Agent Skill

运行 `make client` 构建 `./fenfa`（需要 Go 1.25.8+；本地运行 `make run` 另需 Node.js 与 C 编译器）：

```bash
printf '%s' "$FENFA_TOKEN" | fenfa auth login --server https://ota.example.com --token-stdin
fenfa doctor --json
fenfa release publish --product my-app --product-name "My App" --version 1.4.0 --create-missing --public --json ./dist/*
fenfa skill install --target agents && fenfa schema
```

### 远程 MCP

设置 `-e FENFA_MCP_ENABLED=true`（或 `server.mcp_enabled`）与 `FENFA_PRIMARY_DOMAIN`，宿主以 Streamable HTTP 连接 `/mcp` 并附带 `Authorization: Bearer <管理员 Token>`。流程：`fenfa_create_product` → `fenfa_ensure_variant` → `fenfa release upload --variant <id>` → `fenfa_inspect_product` → `fenfa_publish_product`。

## 配置与架构

完整配置见 [`docs/config.example.json`](docs/config.example.json)，路由见 [`internal/server/router.go`](internal/server/router.go)，CLI 契约见 `fenfa schema`。环境变量：`FENFA_PORT`、`FENFA_DATA_DIR`、`FENFA_PRIMARY_DOMAIN`、`FENFA_MCP_ENABLED`、`FENFA_ADMIN_TOKEN`、`FENFA_UPLOAD_TOKEN`、`FENFA_SIGNING_DIR`（策略与凭证见 [`internal/server/handlers/release_signing.go`](internal/server/handlers/release_signing.go)，容器 UID `10001`）。

- `cmd/fenfa`、`internal/cli`、`internal/client` — 独立纯 Go CLI 与 HTTP SDK
- `cmd/server`、`internal/server`、`internal/store`、`internal/web` — Gin 服务端、SQLite/GORM 与内嵌前端
- `web/front`、`web/admin`、`skills/fenfa` — React/Vite 前端与内嵌 Agent Skill

## 开源协议

[MIT](LICENSE)

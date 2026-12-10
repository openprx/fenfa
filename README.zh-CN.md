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
  -e FENFA_ADMIN_TOKEN -e FENFA_PRIMARY_DOMAIN \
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

### 个人 Token

管理员可以为每个人签发独立 Token（`ffp_` 开头），并分配可操作的产品。持有人在 CLI、REST 与 MCP 中只能看到并完全控制分配给自己的产品，自己新建的产品自动归自己；系统设置、设备、事件、Apple 注册与 Token 管理仍只对配置的管理员 Token 开放。持有人也可以直接用它登录管理后台，只看到并管理自己的产品，也能新建产品。登录只校验 Token 的哈希。设置了 `FENFA_SECRET_KEY` 时，明文还会加密保存，管理员可在「Token」页随时再次复制；未设置时，明文只在创建或轮转时显示一次。此前创建或未设置密钥时创建的 Token，轮转一次后即可复制。轮转会换成新 Token、旧 Token 立即失效，使用人和产品权限不变。可在管理后台「Token」页管理，或：

```bash
fenfa token create --name "张三" --products my-app,other-app   # 输出 Token 明文
fenfa token update tok_xxx --products my-app                   # 替换产品；--products "" 清空
fenfa token rotate tok_xxx --yes                               # 轮转：输出新的 Token 明文，旧 Token 立即失效
fenfa token delete tok_xxx --yes                               # 立即吊销
```

### 更新通知（Webhook）

管理员和持有该产品的个人 Token 都可以在产品页的「更新通知」里为每个产品配置一个 Webhook：钉钉自定义机器人（卡片消息，底部每个平台一个下载按钮，可选「加签」密钥；用「自定义关键词」时关键词设为 `新版本`），或通用 JSON 地址。同一产品的上传会合并：最后一个新版本上传 2 分钟内没有新包，就发出一条消息，列出各平台的版本、下载或安装链接和更新内容。未公开的产品或已下架的平台不会通知。JSON 地址收到 `{"event":"release.published","product":{id,slug,name,url},"releases":[{id,variant_id,platform,arch,version,build,channel,changelog,size_bytes,sha256,created_at,page_url,download_url}]}`；设置密钥后带 `X-Fenfa-Signature: sha256=<HMAC-SHA256(密钥, 请求体) 的十六进制>`。地址和密钥不会经 API 返回。

### 远程 MCP

设置 `-e FENFA_MCP_ENABLED=true`（或 `server.mcp_enabled`）与 `FENFA_PRIMARY_DOMAIN`，宿主以 Streamable HTTP 连接 `/mcp` 并附带 `Authorization: Bearer <管理员或个人 Token>`。

- 工具：`fenfa_list_products`、`fenfa_inspect_product`、`fenfa_create_product`、`fenfa_ensure_variant`、`fenfa_update_product`、`fenfa_update_variant`、`fenfa_update_release`、`fenfa_publish_product`、`fenfa_unpublish_product`、`fenfa_delete_product`、`fenfa_delete_variant`、`fenfa_delete_release`；管理员 Token 另有 `fenfa_list_events`、`fenfa_list_devices`。删除工具要求 `confirm` 参数重复填写资源的完整 ID。
- 资源 `fenfa://skill`（Agent Skill 全文），提示模板 `fenfa_release_workflow`。
- 安装包无法经 MCP 上传。流程：`fenfa_create_product` → `fenfa_ensure_variant` → `fenfa release upload --variant <id>` → `fenfa_inspect_product` → `fenfa_publish_product`（没有可安装版本时会拒绝发布）。
- MCP 只接受发往 `primary_domain`、`secondary_domains` 或本机地址的请求。反向代理须转发原始 Host，例如 nginx 的 `proxy_set_header Host $host;`，否则返回 403。

## 配置与架构

完整配置见 [`docs/config.example.json`](docs/config.example.json)，路由见 [`internal/server/router.go`](internal/server/router.go)，CLI 契约见 `fenfa schema`。环境变量：`FENFA_PORT`、`FENFA_DATA_DIR`、`FENFA_PRIMARY_DOMAIN`、`FENFA_MCP_ENABLED`、`FENFA_ADMIN_TOKEN`、`FENFA_SIGNING_DIR`（策略与凭证见 [`internal/server/handlers/release_signing.go`](internal/server/handlers/release_signing.go)，容器 UID `10001`）、`FENFA_SECRET_KEY`（32 字节随机值的 base64，用 `openssl rand -base64 32` 生成；用于加密 `/admin/api/signing/secrets` 管理的签名材料，数据库里有配置的变体优先于 `FENFA_SIGNING_DIR`；`POST /admin/api/signing/ios-certificate` 用系统设置里的 App Store Connect 密钥申请 Apple Distribution 证书并存入其中，会占用团队有限的证书名额）。

- `cmd/fenfa`、`internal/cli`、`internal/client` — 独立纯 Go CLI 与 HTTP SDK
- `cmd/server`、`internal/server`、`internal/store`、`internal/web` — Gin 服务端、SQLite/GORM 与内嵌前端
- `web/front`、`web/admin`、`skills/fenfa` — React/Vite 前端与内嵌 Agent Skill

## 开源协议

[MIT](LICENSE)

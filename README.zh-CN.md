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

测试者登记了一台还没登记到 Apple 的 iOS 设备时，产品的 Webhook 会收到一次提醒：钉钉卡片标题为「<产品名> 有新设备待登记」（用「自定义关键词」时需再加关键词 `新设备`），JSON 地址收到 `{"event":"device.pending","product":{...},"releases":[],"device":{id,name,model,os_version,admin_url}}`。管理员把设备登记到 Apple 后，Fenfa 会在后台重签每个开了服务端签名的 iOS 平台的最新版本（仅限描述文件里还没有这些设备的），测试者无需等新包即可安装；结果在「分发记录」里显示为「重签」或「重签失败」。存放在 S3 的安装包需要启用 `server.private_s3` 才能重签。服务端签名只在已存的 Ad Hoc 描述文件包含 Apple 账号里全部已启用设备时才复用它；新建描述文件后，会删除 Fenfa 之前为同一 Bundle ID 建的旧 Ad Hoc 描述文件。

### macOS 公证

开了「自动签名公证」的 macOS 平台，由服务器签名并公证。没开的平台只接受 Apple 已公证的安装包：每次上传都用 `rcodesign staple` 在线查询公证记录。dmg 或 pkg 本身要用 Developer ID 签名并公证（只公证里面的 App 不够），通过后发布装订好的版本；zip 里要有一个 `.app`，检查通过后原样发布。其他情况返回 `422 NOT_NOTARIZED`，版本不发布。已公证的版本在安装页显示「已公证」。

### 安装页访问控制

产品安装页默认公开。管理员和持有该产品的个人 Token 可以在产品页的「访问控制」里改为「需要密码」（密码只存加盐的 PBKDF2 哈希）或「仅分享链接」。分享链接形如 `/products/<路径别名>?s=<令牌>`，有效期 1、7 或 30 天，两种模式下都能用，可随时再次复制或吊销。输对密码或打开有效链接后，浏览器得到该产品的 HttpOnly Cookie：密码最长 30 天，分享链接不超过链接本身的有效期。修改密码或访问方式、吊销链接后，原来的访问权限立即失效。没有权限时，产品 JSON、下载、iOS 清单和设备登记都返回 `403 ACCESS_REQUIRED`；产品 JSON 里的下载和清单链接带有 24 小时有效的签名参数 `a`，因为 iOS 获取它们时不带 Cookie。这类产品的 Webhook 消息改为指向安装页，旧版 `/api/apps/:id` 接口只服务公开产品。S3 下载默认使用配置的对象公开地址。启用 `server.private_s3` 后，Fenfa 会在权限校验通过后签发限时 S3 地址。两个办公网的自动分流配置见[共享下载缓存](docs/shared-lan-cache.zh-CN.md)。

### 应用内更新检查

应用无需 Token 即可查询最新版本：`GET /api/products/<产品 ID 或路径别名>/latest?platform=ios|android|macos|windows|linux`，可选 `arch`、`channel`（精确匹配）和 `build`（当前运行的构建号）。只看已上架的平台，与安装页一样取构建号最大、其次上传最新的版本。返回 `{"ok":true,"data":{product:{id,slug,name},platform,arch,version,build,channel,changelog,min_os,size_bytes,sha256,created_at,page_url,download_url,update_available}}`；传了 `build` 才有 `update_available`（最新构建号大于 `build`），只有公开产品才有 `download_url`，否则应用应引导用户打开 `page_url`。没有匹配的版本时返回 404。

### 版本保留

在产品页「编辑产品」里设置「每个平台保留最近 N 个版本」（`retain_releases`，0 表示全部保留）。每次上传后，该平台超出 N 个的旧版本连同安装包一起删除，新上传的版本始终保留。产品页会显示占用空间和版本数。

### 备份与恢复

在「系统设置」的「定时备份」里启用定时备份，设置间隔（1 至 168 小时，默认 24）和保留份数（默认 7）；「立即备份」会马上执行一次（`POST /admin/api/backup/run`）。每次备份用 `VACUUM INTO` 生成一致的 SQLite 快照，gzip 压缩后上传到系统设置里的 S3/R2 存储桶，对象名为 `backups/fenfa-<UTC 时间>.db.gz`；即使存储类型为 Local，也要填写 S3 凭据。备份包含产品、版本记录、设备、Token、设置和加密的签名材料，不含存放在本地磁盘的安装包文件。数据库里的 S3 密钥和 Apple 私钥是明文，备份存储桶务必设为私有。恢复步骤：

1. 下载备份对象，运行 `gunzip fenfa-<时间>.db.gz`。
2. 停止容器：`docker stop fenfa`。
3. 用解压出的文件替换 `/data` 卷里的 `fenfa.db`，并删除旁边的 `fenfa.db-wal` 和 `fenfa.db-shm`（如有）。
4. 使用相同的 `FENFA_SECRET_KEY` 启动容器（签名材料需要它解密）：`docker start fenfa`。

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

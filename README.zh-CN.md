<p align="center">
  <strong>Fenfa</strong> &nbsp;·&nbsp; 自托管应用分发平台
</p>

<p align="center">
  <a href="https://github.com/openprx/fenfa/blob/main/LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License"></a>
  <a href="https://github.com/openprx"><img src="https://img.shields.io/badge/org-OpenPRX-8b5cf6" alt="OpenPRX"></a>
</p>

<p align="center">
  <a href="README.md">English</a>
</p>

---

Fenfa（分发）是一个自托管的多平台应用分发系统，支持 iOS、Android、macOS、Windows、Linux。上传安装包后自动生成下载页面和二维码，通过管理后台统一管理。

隶属于 [OpenPRX](https://github.com/openprx) 开源生态 — 面向开发团队的基础设施。

## 特性

- **多平台** — iOS (IPA)、Android (APK)、macOS、Windows、Linux
- **智能上传** — 自动从安装包解析 Bundle ID、版本号、图标
- **iOS UDID 绑定** — Ad-Hoc 分发的设备注册流程
- **产品页面** — 公开下载页，带二维码和智能平台检测
- **管理后台** — 产品、变体、版本、设备、系统设置一站式管理
- **S3/R2 存储** — 可选 S3 兼容对象存储（Cloudflare R2、AWS S3、MinIO）
- **Apple 开发者 API** — 自动注册设备到 Apple 开发者账号
- **Docker 服务端与独立 CLI** — Agent 或 CI 可通过 `fenfa release publish --json` 批量发布多平台安装包
- **SQLite** — 零外部依赖，数据存储在单个文件
- **多语言** — 中英文界面

## 快速开始

### 用 Docker 运行服务端

从仓库根目录运行以下命令。先通过环境变量提供自己的 `FENFA_ADMIN_TOKEN`。如需单独授权上传，设置 `FENFA_UPLOAD_TOKEN`。对外分发时，将 `FENFA_PRIMARY_DOMAIN` 设为用户能访问的 HTTPS 地址。

```bash
docker build -t fenfa-server:local .
docker run -d --name fenfa --restart=unless-stopped \
  -p 127.0.0.1:8000:8000 \
  -e FENFA_ADMIN_TOKEN -e FENFA_UPLOAD_TOKEN -e FENFA_PRIMARY_DOMAIN \
  -v fenfa-data:/data -v fenfa-uploads:/app/uploads \
  fenfa-server:local
```

打开 `http://localhost:8000/admin`，使用管理员 Token 登录。也可以按 [配置示例](docs/config.example.json) 填写 `auth.admin_tokens`，再将文件只读挂载到 `/app/config.json`。升级已有部署时，沿用原有数据卷和上传卷。

### 安装独立客户端

在 Agent 或 CI 所在机器上，从项目 Release 选择对应操作系统和架构的客户端压缩包，解压后把 `fenfa`（Windows 为 `fenfa.exe`）放入 `PATH`。版本标签的发布流程会生成 macOS、Linux、Windows 的 amd64 和 arm64 安装包，并将服务端镜像推送到该仓库的 GHCR。

也可在仓库根目录用 Go 1.25.8 或更高版本运行 `make client`，生成 `./fenfa`。本地开发服务端可运行 `make run`，还需要支持 Vite 的 Node.js 和 C 编译器。

## CLI 与 Agent Skill

客户端通过 HTTP API 连接服务端，支持 JSON 输出、发布预演、批量上传和内嵌 Agent Skill。

```bash
# 登录并验证服务端连通性与权限范围
printf '%s' "$FENFA_TOKEN" | fenfa auth login --server https://ota.example.com --token-stdin
fenfa doctor --json

# 一条命令完成多平台构建产物识别、建产品/变体、批量上传并公开上线
fenfa release publish \
  --product my-app --product-name "My App" --version 1.4.0 \
  --create-missing --public --json \
  ./dist/MyApp-arm64.dmg ./dist/MyApp-x64.exe ./dist/MyApp.ipa ./dist/MyApp.apk

# 一键安装内嵌 Agent Skill（支持 agents / claude / codex / cursor）
fenfa skill install --target agents
fenfa schema   # 输出机器可读命令 schema
```

### 远程 Agent 通过 MCP 发布

服务端默认关闭 MCP。在上面的 `docker run` 命令中加入 `-e FENFA_MCP_ENABLED=true`，并将 `FENFA_PRIMARY_DOMAIN` 设为实际分发域名，如 `https://ota.example.com`。也可在配置文件中设置 `server.mcp_enabled`。

在 Agent 宿主中选择 **Streamable HTTP**，连接 `https://ota.example.com/mcp`。在宿主的密钥设置中配置 `Authorization: Bearer <管理员 Token>`。连接使用预配置的管理员 Token，需要支持自定义请求头的宿主。

1. Agent 用 `fenfa_create_product` 创建草稿，再用 `fenfa_ensure_variant` 获取各平台的变体 ID。
2. 构建机用上传权限的 Token 运行 `fenfa release upload ./dist/app.dmg --variant <变体ID> --version 1.4.0 --build 42 --json`，每个安装包上传一次。
3. Agent 用 `fenfa_inspect_product` 核对各平台的版本和构建号。确认齐全后，用 `fenfa_publish_product` 上架并取得公开安装页链接。

## 配置

完整配置参考 [`docs/config.example.json`](docs/config.example.json)，路由定义见 [`internal/server/router.go`](internal/server/router.go)，CLI 契约可运行 `fenfa schema` 查看。

### 环境变量

支持通过环境变量覆盖配置（无需 config.json）：

| 变量 | 说明 |
|------|------|
| `FENFA_PORT` | HTTP 端口 |
| `FENFA_DATA_DIR` | 数据库目录 |
| `FENFA_PRIMARY_DOMAIN` | 主域名 |
| `FENFA_MCP_ENABLED` | 启用远程 MCP，默认 `false` |
| `FENFA_ADMIN_TOKEN` | 管理员 Token |
| `FENFA_UPLOAD_TOKEN` | 上传 Token |
| `FENFA_SIGNING_DIR` | 可选的发布签名策略和凭据目录 |

签名策略与各平台凭证文件要求见 [`internal/server/handlers/release_signing.go`](internal/server/handlers/release_signing.go)（容器运行用户 UID `10001`）。

## 架构

```
请求 → Gin 路由 → 认证中间件 → Handler → GORM → SQLite
```

```
cmd/fenfa/           独立客户端入口（`fenfa`）
cmd/server/          Docker 服务端入口（`fenfa-server`）
internal/cli/        CLI 子命令与多平台声明式发布器
internal/client/     Go HTTP 客户端 SDK 与 Profile 配置存储
internal/server/     HTTP 处理器和路由
internal/store/      数据模型 (GORM + SQLite)
internal/web/        内嵌前端资源 (go:embed)
skills/fenfa/        内嵌 Agent Skill（`SKILL.md`）
web/front/           公开下载页 (React + TypeScript + Vite)
web/admin/           管理后台 (React + TypeScript + Vite)
```

## 参与贡献

Fenfa 是 [OpenPRX](https://github.com/openprx) 的一部分，欢迎提交 Issue 和 Pull Request。

## 开源协议

[MIT](LICENSE)

# 发布前签名与公证

Fenfa 可以在后台和 CLI 上传时自动处理安装包。服务端按变体启用签名策略，处理成功后才创建发布记录。已有版本可继续下载。

## 配置 Docker

将签名材料放在仓库外的专用目录。使用只读挂载，并确认容器运行用户 UID `10001` 有权读取目录和文件。以下配置添加到现有 Fenfa 服务下。

```yaml
environment:
  FENFA_SIGNING_DIR: /run/fenfa/signing
volumes:
  - /absolute/path/to/fenfa-signing:/run/fenfa/signing:ro
```

为需要自动处理的变体创建对应的子目录。目录名使用 Fenfa 返回的变体 ID，例如 `var_0123456789abcdef`。在子目录中创建 `policy.json`。签名策略在每次上传时读取，添加或更新已挂载目录中的策略文件可立即生效。

## macOS 自动公证

在变体目录中添加 `policy.json`。

```json
{"platform":"macos"}
```

在 Fenfa 后台的 Apple Developer 设置中保存有公证权限的团队 API 密钥，包括 Key ID、Issuer ID 和 `.p8` 文件。包内的应用及其嵌套代码需要提前正确签名，并满足 Apple 的公证要求。

- DMG 和 PKG 会先尝试获取并附加已有公证票据。没有可用票据时，服务端提交给 Apple，等待通过后附加票据。
- 需要签名外层安装包时，可在变体目录放入 `developer-id.p12` 和单行密码文件 `password`。DMG 使用 Developer ID Application，PKG 使用 Developer ID Installer。
- ZIP 会等待 Apple 给出公证结果。ZIP 文件本身无法直接附加公证票据。

## iOS Ad Hoc 重签

在 `policy.json` 中填写主应用的实际 Bundle ID。

```json
{"platform":"ios","identifier":"com.example.app"}
```

在同一目录放入 `distribution.p12`、单行密码文件 `password` 和 `profiles/`。在 `profiles/` 中为主应用以及各个随包发布的扩展放入匹配的 Ad Hoc 描述文件，文件名为 `<Bundle ID>.mobileprovision`。每份描述文件须包含所用的签名证书和需要安装的设备。

上传已有 Ad Hoc 描述文件的 IPA 时，Fenfa 使用配置的身份和描述文件重签。登记新设备后，需要更新变体目录中的描述文件，之后上传的 IPA 才会包含新设备。

## Android APK 签名

在 `policy.json` 中填写 APK 的实际包名和密钥别名。

```json
{"platform":"android","identifier":"com.example.app","key_alias":"release"}
```

在同一目录放入 `android.keystore`、单行密码文件 `store-password` 和 `key-password`。给已在分发的应用补签时，使用与已上线版本匹配的发版密钥，确保用户可以覆盖升级。

服务端会验证已有签名。签名有效时直接保留上传文件，未签名时签名并再次验证，已有签名但验证失败时拒绝发布。

## 成功与失败

签名、上传后校验或公证失败时，接口返回错误，Fenfa 不会创建该版本的下载链接。修正凭据、描述文件或安装包后重新上传。macOS 公证最多等待 Apple 20 分钟。客户端需要保持请求连接直到服务端返回结果。

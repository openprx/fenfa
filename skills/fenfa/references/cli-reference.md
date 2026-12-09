# Fenfa CLI Reference

## Configuration & Environment Precedence

Connection settings are resolved in strict order:
1. CLI flags: `--server` (`--url`), `--token`, `--upload-server`, `--profile`, `--config`
2. Environment variables: `FENFA_SERVER` / `FENFA_URL`, `FENFA_TOKEN`, `FENFA_UPLOAD_URL`, `FENFA_PROFILE`, `FENFA_CONFIG`
3. Active profile in `~/.config/fenfa/config.json` (permissions `0600`)

Global flags can be placed **anywhere** before `--` (before or after subcommands and positional arguments).

## Exit Codes

| Code | Meaning | Typical Agent Action |
|------|---------|----------------------|
| `0` | Success | Proceed |
| `1` | General error | Inspect error message |
| `2` | Invalid usage / flags / ambiguous artifact | Fix arguments or pass `--artifact platform:arch:type=path` |
| `3` | Authentication / permission error | Check `fenfa auth status --json` or token scope |
| `4` | Resource not found | Create resource or pass `--create-missing` |
| `5` | Server or network error | Check `fenfa doctor --json` and retry |
| `6` | Partial failure in batch command | Read `data.results`, retry only failed items |

## Supported Platforms & Automatic Artifact Detection

| Extension | Default Platform | Default Installer Type | Arch Hints Recognized in Filename |
|-----------|------------------|------------------------|-----------------------------------|
| `.ipa` | `ios` | `ipa` | defaults to `arm64` |
| `.apk` | `android` | `apk` | `arm64`/`arm64-v8a`, `x86_64`/`x64`, `armv7`/`armeabi-v7a`, `universal` (default `arm64`) |
| `.dmg`, `.pkg` | `macos` | `dmg`, `pkg` | `arm64`/`aarch64`/`apple-silicon`, `x86_64`/`x64`/`amd64`/`intel`, `universal` |
| `.exe`, `.msi` | `windows` | `exe`, `msi` | `arm64`/`aarch64`, `x86_64`/`x64`/`amd64`/`win64`, `x86`/`ia32`/`win32` |
| `.AppImage`, `.deb`, `.rpm` | `linux` | `appimage`, `deb`, `rpm` | `arm64`/`aarch64`, `x86_64`/`x64`/`amd64`, `armv7` |
| `.tar.gz` | inferred from name (default `linux`) | `tar.gz` | same as above |
| `.zip` | inferred from name (`mac`/`darwin`/`win`/`linux`) | `zip` | same as above |

Explicit override syntax for `--artifact`:
```
--artifact <platform>[:<arch>[:<installer_type>]]=<file_path>
```
Examples:
- `--artifact macos:arm64:zip=./dist/MyApp-mac.zip`
- `--artifact windows:x86_64:exe=./dist/Setup.exe`
- `--artifact ios=./dist/MyApp.ipa`

## Declarative Release Manifest (`--manifest`)

Pass `--manifest release.json` to `fenfa release publish`:

```json
{
  "product": "my-app",
  "product_name": "My App",
  "description": "Cross-platform desktop and mobile client",
  "version": "1.4.0",
  "build": 42,
  "channel": "beta",
  "changelog_file": "RELEASE_NOTES.md",
  "create_missing": true,
  "public": true,
  "artifacts": [
    {
      "file": "dist/MyApp-1.4.0-arm64.dmg",
      "platform": "macos",
      "arch": "arm64",
      "installer_type": "dmg",
      "min_os": "14.0"
    },
    {
      "file": "dist/MyApp-1.4.0-x64.exe",
      "platform": "windows",
      "arch": "x86_64",
      "installer_type": "exe"
    },
    {
      "file": "dist/MyApp.ipa"
    },
    {
      "file": "dist/MyApp.apk"
    }
  ]
}
```

Relative file paths inside the manifest are resolved relative to the manifest file's directory. CLI flags passed alongside `--manifest` override manifest defaults.

## Command Summary

- **Diagnostics**: `fenfa doctor --json`, `fenfa schema`, `fenfa version --json`
- **Auth**: `fenfa auth login|status|profiles|use|logout`
- **Products**: `fenfa product list|get|create|update|publish|unpublish|delete`
- **Variants**: `fenfa variant list|create|ensure|update|stats|delete`
- **Releases**: `fenfa release list|parse|upload|publish|delete`
- **iOS Devices**: `fenfa device list|register|apple-status|apple-list|export`
- **Events**: `fenfa event list|export`
- **Settings**: `fenfa settings get|set`
- **Skill**: `fenfa skill print|install`

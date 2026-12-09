---
name: fenfa
description: Operate a Fenfa multi-platform app distribution server via the standalone CLI or a connected remote MCP endpoint. Use when creating products and platform variants, uploading or batch-publishing builds, toggling product visibility, managing iOS devices, inspecting events, or configuring Fenfa settings.
---

# Fenfa Agent Skill

Use a connected Fenfa MCP endpoint to coordinate remote publishing. Use the standalone `fenfa` CLI on the host with the installer files for uploads. The CLI also supports the full workflow on a single host.

## Publishing with a connected MCP host

1. Discover tools on the configured `/mcp` connection. The host supplies its administrator credential as a request header. Keep credentials out of prompts and tool arguments.
2. Call `fenfa_create_product` with `name` and a stable `slug` for a new draft. For a known product, call `fenfa_inspect_product` with its ID or slug.
3. Call `fenfa_ensure_variant` with `product`, `platform`, and the package's `arch` and `installer_type` where applicable. Give each returned `id` to the corresponding build job.
4. On the build host, set `FENFA_SERVER` and provide the upload token through `FENFA_TOKEN`. Run `fenfa release upload ./dist/app.dmg --variant <variant-id> --version 1.4.0 --build 42 --json` for each package. Keep the returned release IDs.
5. Call `fenfa_inspect_product` and match the expected variant IDs, release IDs, versions, and builds. If any are missing, retry only the missing uploads. Once the user has authorized publication and the uploads match, call `fenfa_publish_product` with `product` and return its `page_url`.

## Golden Rules for Agents

1. **Pass `--json`** on CLI read/write commands. Each CLI response uses a deterministic envelope:
   - Success (stdout, exit `0`): `{"ok": true, "data": ...}`
   - Error (stderr, exit `!= 0`): `{"ok": false, "error": {"code": "...", "message": "...", "exit_code": N}}`
2. **Never echo or log secrets.** Prefer saved profiles (`~/.config/fenfa/config.json`) or `FENFA_TOKEN` / `--token-stdin` rather than putting tokens into shell command lines when avoidable.
3. **Preview before batch publishing.** Run `fenfa release publish ... --dry-run --json` first to verify platform/arch detection and variant matching before uploading large binaries.
4. **Never pass `--yes` to destructive commands (`product delete`, `variant delete`, `release delete`) unless the user explicitly asked to delete that resource.**
5. **Respect exit codes:**
   - `0`: success
   - `2`: invalid arguments / ambiguous artifact (fix flags and retry)
   - `3`: authentication or permission error (run `fenfa auth status --json`)
   - `4`: resource not found (create it or pass `--create-missing`)
   - `5`: server or network error
   - `6`: partial failure in batch operation (inspect `data.results` and retry only failed items)

## 1. Verify Connection & Auth

Before mutating anything, verify connectivity and token scope (`admin` vs `upload`):

```bash
fenfa doctor --json
```

If unconfigured (exit `3` or `NO_SERVER` / `NO_TOKEN`), ask the user for the server URL and token (or use `FENFA_SERVER` and `FENFA_TOKEN`), then save a profile:

```bash
printf '%s' "$FENFA_TOKEN" | fenfa auth login --server https://ota.example.com --token-stdin --json
```

If `fenfa` is not installed yet, install the standalone executable for your OS and architecture from the project release, or build the client from source (`make client`). You can also inspect the full live command catalog at any time with:

```bash
fenfa schema
```

## 2. Multi-Platform Publish Workflow (Preferred)

When the user has built one or more installers across platforms (e.g. macOS arm64/x64, Windows, Linux, iOS, Android), use `fenfa release publish`.

### Step A — Dry-run plan

```bash
fenfa release publish \
  --product my-app \
  --product-name "My App" \
  --version 1.4.0 \
  --build 42 \
  --changelog-file RELEASE_NOTES.md \
  --create-missing \
  --public \
  --dry-run \
  --json \
  ./dist/MyApp-1.4.0-arm64.dmg \
  ./dist/MyApp-1.4.0-x64.dmg \
  ./dist/MyApp-1.4.0-x64.exe \
  ./dist/MyApp-1.4.0.ipa \
  ./dist/MyApp-1.4.0.apk
```

- Or scan a directory: `--dir ./dist`
- If a file has an ambiguous extension (such as `.zip` without a platform hint in its name), pass an explicit mapping:
  ```bash
  --artifact macos:arm64:zip=./dist/app-mac.zip
  --artifact windows:x86_64:zip=./dist/app-win.zip
  ```
- For complex CI/multi-platform releases, write a JSON manifest and pass `--manifest release.json`. See `references/cli-reference.md` for the exact manifest schema.

### Step B — Execute publish

Re-run the exact same command without `--dry-run`.

### Step C — Report concise release receipt

If the final visibility update fails after all uploads succeed (`PRODUCT_PUBLISH_FAILED`, exit 6), keep the returned release IDs and retry only `fenfa product publish <product-id> --json`.

From `data`:
- Share `data.page_url` (public install page).
- Summarize each uploaded platform/arch with its `release_id`, `version`, and `download_url` (plus `ios_install_url` for iOS).
- If exit code is `6` (`PARTIAL_PUBLISH`), report which platforms succeeded and which failed (`data.results[].error`), and offer to retry only the failed artifacts.

## 3. Granular Resource Operations

### Products

```bash
fenfa product list --json
fenfa product get <id-or-slug> --json
fenfa product create --name "My App" --slug my-app --description "..." --if-not-exists --json
fenfa product publish my-app --json
fenfa product unpublish my-app --json
```

### Variants

```bash
fenfa variant list my-app --json
fenfa variant ensure my-app --platform macos --arch arm64 --installer-type dmg --min-os "14.0" --json
fenfa variant stats <variant-id> --json
```

### Single Release Upload & Inspect

```bash
fenfa release parse ./build/app.ipa --json
fenfa release upload ./build/app.ipa --product my-app --changelog "Fix crash" --create-missing --json
fenfa release list my-app --json
```

### iOS UDID Devices & Apple Developer Portal

```bash
fenfa device list --unregistered --json
fenfa device apple-status --json
fenfa device register --all-unregistered --json
```

If batch registration exits with code `6`, inspect `data.results` where `success == false` and retry only those device IDs:

```bash
fenfa device register <failed-id-1> <failed-id-2> --json
```

### Events & System Settings

```bash
fenfa event list --type download --limit 50 --json
fenfa settings get --json
fenfa settings set --organization "My Org" --json
```

For full flags, manifest format, and artifact detection rules, read `references/cli-reference.md`.

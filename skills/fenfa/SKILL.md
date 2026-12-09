---
name: fenfa
description: Operate a Fenfa multi-platform app distribution server via the standalone CLI or a connected remote MCP endpoint. Use when creating products and platform variants, uploading or batch-publishing builds, toggling product visibility, managing iOS devices, inspecting events, or configuring Fenfa settings.
---

# Fenfa Agent Skill

Use `fenfa schema` for the live CLI command catalog, flags, exit codes, artifact detection rules, and release manifest schema, and MCP `tools/list` for remote tool schemas.

## Irreducible Operational Rules

1. **Keep secrets out of prompts, logs, and MCP arguments.** Supply the MCP admin credential via the host request header, and pass CLI credentials via saved profiles, `FENFA_TOKEN`, or `--token-stdin`.
2. **Use `--json` on CLI commands** and handle partial failures (exit `6` or `PRODUCT_PUBLISH_FAILED`) by preserving returned release IDs and retrying only failed uploads or `fenfa product publish <id> --json`.
3. **Preview batch publishes first** with `fenfa release publish ... --dry-run --json` before uploading binaries.
4. **Never pass `--yes`** to delete commands (`product|variant|release delete`) unless the user explicitly asked to delete that resource.
5. **Coordinate remote MCP + build-host uploads safely:** create/inspect draft products and variants over MCP (`fenfa_create_product`, `fenfa_ensure_variant`), upload binaries from the build host with `fenfa release upload --variant <id> --json`, verify via `fenfa_inspect_product`, and call `fenfa_publish_product` only after user authorization.

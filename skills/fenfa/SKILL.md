---
name: fenfa
description: Operate a Fenfa multi-platform app distribution server. Use the remote MCP endpoint to list, inspect, create, update, publish, unpublish, and delete products, variants, and releases (admin tokens also list devices and events); use the standalone CLI to upload or batch-publish builds and for admin-only work such as iOS device registration, settings, and personal token management.
---

# Fenfa Agent Skill

Use `fenfa schema` for the live CLI command catalog, flags, exit codes, artifact detection rules, and release manifest schema, and MCP `tools/list` for remote tool schemas.

## Irreducible Operational Rules

1. **Keep secrets out of prompts, logs, and MCP arguments.** Supply the MCP credential via the host request header, and pass CLI credentials via saved profiles, `FENFA_TOKEN`, or `--token-stdin`. Never print a token returned by `fenfa token create` except to the person it belongs to.
2. **Know your credential.** A personal token (`ffp_...`) sees and fully controls only its assigned products plus products it creates; other products report "not found". Settings, devices, events, Apple registration, and token management need a configured admin token. Check with `fenfa auth status --json`.
3. **Use `--json` on CLI commands** and handle partial failures (exit `6` or `PRODUCT_PUBLISH_FAILED`) by preserving returned release IDs and retrying only failed uploads or `fenfa product publish <id> --json`.
4. **Preview batch publishes first** with `fenfa release publish ... --dry-run --json` before uploading binaries.
5. **Deleting is irreversible and needs explicit user intent.** Never pass `--yes` to CLI deletes, or call `fenfa_delete_*` over MCP, unless the user explicitly asked to delete that resource. MCP deletes require `confirm` to repeat the exact `prd_`/`var_`/`rel_` ID from `fenfa_inspect_product`.
6. **Coordinate remote MCP + build-host uploads safely:** find or create the product (`fenfa_list_products`, `fenfa_create_product`) and variants (`fenfa_ensure_variant`) over MCP, upload binaries from the build host with `fenfa release upload --variant <id> --json`, verify via `fenfa_inspect_product`, and call `fenfa_publish_product` only after user authorization. Publishing fails until a published variant has a release.

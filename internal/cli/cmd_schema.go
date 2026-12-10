package cli

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func structJSONFields(t reflect.Type) []map[string]any {
	fields := make([]map[string]any, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, rest, _ := strings.Cut(tag, ",")
		fields = append(fields, map[string]any{"name": name, "type": f.Type.String(), "required": rest != "omitempty"})
	}
	return fields
}

func (a *App) runSchema(_ []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa schema\n\nOutputs a machine-readable JSON schema of CLI commands, flags, exit codes, artifact rules, and manifest fields.\n")
		return nil
	}
	a.writeJSON(map[string]any{
		"name": "fenfa", "version": a.Version, "commit": a.Commit,
		"config_precedence": []string{
			"cli_flags (--server/--url, --token, --upload-server, --profile, --config)",
			"env (FENFA_SERVER/FENFA_URL, FENFA_TOKEN, FENFA_UPLOAD_URL, FENFA_PROFILE, FENFA_CONFIG)",
			"profile (~/.config/fenfa/config.json, 0600)",
		},
		"global_flags_note":    "Global flags may appear anywhere before '--'.",
		"artifact_flag_syntax": "--artifact <platform>[:<arch>[:<installer_type>]]=<file_path>",
		"artifact_detection":   ArtifactDetectionRules(),
		"manifest_schema": map[string]any{
			"fields":          structJSONFields(reflect.TypeOf(ReleaseManifest{})),
			"artifact_fields": structJSONFields(reflect.TypeOf(ManifestArtifact{})),
			"path_resolution": "Relative artifact file paths resolve relative to the manifest file directory; CLI flags override manifest defaults.",
		},
		"global_flags": []map[string]any{
			{"name": "--json", "short": "-j", "type": "bool", "description": "Emit deterministic JSON envelope {\"ok\": true, \"data\": ...}"},
			{"name": "--server", "alias": "--url", "env": "FENFA_SERVER|FENFA_URL", "type": "string", "description": "Fenfa server base URL"},
			{"name": "--token", "env": "FENFA_TOKEN", "type": "string", "description": "Admin, upload, or personal (ffp_...) auth token"},
			{"name": "--upload-server", "env": "FENFA_UPLOAD_URL", "type": "string", "description": "Separate upload domain override"},
			{"name": "--profile", "env": "FENFA_PROFILE", "type": "string", "description": "Named profile from ~/.config/fenfa/config.json"},
			{"name": "--config", "env": "FENFA_CONFIG", "type": "string", "description": "Path to CLI config file"},
			{"name": "--quiet", "short": "-q", "type": "bool", "description": "Suppress upload progress output"},
			{"name": "--help", "short": "-h", "type": "bool", "description": "Show command help"},
		},
		"exit_codes": map[string]int{
			"ok": client.ExitOK, "general_error": client.ExitGeneral, "invalid_usage": client.ExitUsage,
			"auth_error": client.ExitAuth, "not_found": client.ExitNotFound, "server_error": client.ExitServer, "partial_failure": client.ExitPartial,
		},
		"commands": []map[string]any{
			{"path": "doctor", "description": "Check CLI config, server health, token scope, storage, and Apple API"},
			{"path": "version", "description": "Print version and commit info"},
			{"path": "schema", "description": "Output machine-readable CLI schema"},
			{"path": "help [command]", "description": "Show command help"},
			{"path": "auth login", "description": "Save and verify server URL + token profile", "flags": []string{"--server", "--token", "--token-stdin", "--upload-server", "--profile", "--no-verify", "--no-activate"}},
			{"path": "auth status", "description": "Show effective profile, sources, server health, and token scope"},
			{"path": "auth profiles", "description": "List saved profiles"},
			{"path": "auth use <profile>", "description": "Switch active profile"},
			{"path": "auth logout", "description": "Remove saved profile", "flags": []string{"--profile"}},
			{"path": "product list", "description": "List products", "flags": []string{"--q", "--published", "--limit", "--offset"}},
			{"path": "product get <id|slug>", "description": "Get product details, variants, and releases"},
			{"path": "product create", "description": "Create product", "flags": []string{"--name", "--slug", "--description", "--published", "--if-not-exists"}},
			{"path": "product update <id|slug>", "description": "Update product metadata", "flags": []string{"--name", "--slug", "--description", "--published"}},
			{"path": "product publish <id|slug>", "description": "Publish product publicly"},
			{"path": "product unpublish <id|slug>", "description": "Unpublish product"},
			{"path": "product delete <id|slug>", "description": "Delete product and all variants/releases", "flags": []string{"--yes", "--force"}},
			{"path": "variant list [product]", "description": "List variants"},
			{"path": "variant create <product>", "description": "Create platform variant", "flags": []string{"--platform", "--arch", "--installer-type", "--identifier", "--name", "--min-os", "--sort-order", "--published"}},
			{"path": "variant ensure <product>", "description": "Idempotently find or create matching variant", "flags": []string{"--platform", "--arch", "--installer-type", "--identifier", "--name", "--min-os", "--sort-order", "--published"}},
			{"path": "variant update <variant-id>", "description": "Update variant", "flags": []string{"--platform", "--arch", "--installer-type", "--identifier", "--name", "--min-os", "--sort-order", "--published"}},
			{"path": "variant stats <variant-id>", "description": "Get download stats and releases for variant"},
			{"path": "variant delete <variant-id>", "description": "Delete variant and releases", "flags": []string{"--yes", "--force"}},
			{"path": "release list <product>", "description": "List releases for product", "flags": []string{"--platform", "--variant"}},
			{"path": "release parse <file>", "description": "Inspect package metadata", "flags": []string{"--local"}},
			{"path": "release upload <file>", "description": "Upload single artifact", "flags": []string{"--variant", "--product", "--platform", "--arch", "--installer-type", "--create-missing", "--version", "--build", "--channel", "--min-os", "--changelog", "--changelog-file", "--no-smart", "--dry-run"}},
			{"path": "release publish [files...]", "description": "Multi-platform batch publish with auto-detection, auto-provisioning, and dry-run", "flags": []string{"--product", "--product-name", "--description", "--version", "--build", "--channel", "--min-os", "--changelog", "--changelog-file", "--artifact", "--dir", "--manifest", "--create-missing", "--public", "--no-smart", "--dry-run"}},
			{"path": "release update <release-id>", "description": "Update release changelog, channel, or min OS (omitted fields unchanged; empty value clears)", "flags": []string{"--changelog", "--changelog-file", "--channel", "--min-os"}},
			{"path": "release delete <release-id>", "description": "Delete release", "flags": []string{"--yes", "--force"}},
			{"path": "device list", "description": "List bound iOS devices", "flags": []string{"--variant", "--q", "--from", "--to", "--unregistered", "--limit", "--offset"}},
			{"path": "device register [ids...]", "description": "Register iOS devices to Apple Developer Portal", "flags": []string{"--all-unregistered", "--variant"}},
			{"path": "device apple-status", "description": "Test Apple Developer API status"},
			{"path": "device apple-list", "description": "List Apple Developer Portal devices"},
			{"path": "device export", "description": "Export iOS devices CSV", "flags": []string{"--out", "--variant", "--from", "--to"}},
			{"path": "event list", "description": "List distribution events", "flags": []string{"--type", "--variant", "--release", "--from", "--to", "--limit", "--offset"}},
			{"path": "event export", "description": "Export events, releases, or devices CSV", "flags": []string{"--kind", "--out", "--type", "--variant", "--release", "--from", "--to"}},
			{"path": "settings get", "description": "Get system settings (secrets redacted)"},
			{"path": "settings set", "description": "Update system settings (merges partial fields)", "flags": []string{"--primary-domain", "--secondary-domains", "--organization", "--storage-type", "--upload-domain", "--s3-endpoint", "--s3-bucket", "--s3-access-key", "--s3-secret-key", "--s3-public-url", "--apple-key-id", "--apple-issuer-id", "--apple-team-id", "--apple-private-key-file"}},
			{"path": "token list", "description": "List personal access tokens and their products (admin token only)"},
			{"path": "token create", "description": "Create a personal token for one person; the plaintext is printed, and admins can copy it again in the admin console when the server has FENFA_SECRET_KEY. The token fully controls its products, may create products (auto-granted), and works for CLI, REST, and MCP", "flags": []string{"--name", "--products"}},
			{"path": "token update <token-id>", "description": "Rename a token or replace its products (--products \"\" removes all)", "flags": []string{"--name", "--products"}},
			{"path": "token rotate <token-id>", "description": "Replace a token's secret, keeping its name and products; the new plaintext is printed and the old token stops working at once", "flags": []string{"--yes"}},
			{"path": "token delete <token-id>", "description": "Revoke a personal token immediately", "flags": []string{"--yes", "--force"}},
			{"path": "skill print", "description": "Print embedded Fenfa Agent SKILL.md", "flags": []string{"--file"}},
			{"path": "skill install", "description": "Install embedded Fenfa Agent Skill", "flags": []string{"--target", "--dir", "--force"}},
		},
	})
	return nil
}

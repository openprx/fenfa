package cli

import (
	"fmt"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runSchema(_ []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa schema\n\nOutputs a machine-readable JSON schema of all CLI commands, flags, and exit codes for Agent discovery.\n")
		return nil
	}

	schema := map[string]any{
		"name":    "fenfa",
		"version": a.Version,
		"commit":  a.Commit,
		"global_flags": []map[string]any{
			{"name": "--json", "short": "-j", "type": "bool", "description": "Emit deterministic JSON envelope {\"ok\": true, \"data\": ...}"},
			{"name": "--server", "env": "FENFA_SERVER|FENFA_URL", "type": "string", "description": "Fenfa server base URL"},
			{"name": "--token", "env": "FENFA_TOKEN", "type": "string", "description": "Admin or upload auth token"},
			{"name": "--upload-server", "env": "FENFA_UPLOAD_URL", "type": "string", "description": "Separate upload domain override"},
			{"name": "--profile", "env": "FENFA_PROFILE", "type": "string", "description": "Named profile from ~/.config/fenfa/config.json"},
			{"name": "--config", "env": "FENFA_CONFIG", "type": "string", "description": "Path to CLI config file"},
			{"name": "--quiet", "short": "-q", "type": "bool", "description": "Suppress upload progress output"},
		},
		"exit_codes": map[string]int{
			"ok":              client.ExitOK,
			"general_error":   client.ExitGeneral,
			"invalid_usage":   client.ExitUsage,
			"auth_error":      client.ExitAuth,
			"not_found":       client.ExitNotFound,
			"server_error":    client.ExitServer,
			"partial_failure": client.ExitPartial,
		},
		"commands": []map[string]any{
			{"path": "doctor", "description": "Check CLI config, server health, token scope, storage, and Apple API"},
			{"path": "auth login", "description": "Save and verify server URL + token profile", "flags": []string{"--server", "--token", "--token-stdin", "--upload-server", "--profile", "--no-verify", "--no-activate"}},
			{"path": "auth status", "description": "Show effective profile, sources, server health, and token scope"},
			{"path": "auth profiles", "description": "List saved profiles"},
			{"path": "auth use <profile>", "description": "Switch active profile"},
			{"path": "auth logout", "description": "Remove saved profile"},
			{"path": "product list", "description": "List products", "flags": []string{"--q", "--published", "--limit", "--offset"}},
			{"path": "product get <id|slug>", "description": "Get product details, variants, and releases"},
			{"path": "product create", "description": "Create product", "flags": []string{"--name", "--slug", "--description", "--published", "--if-not-exists"}},
			{"path": "product update <id|slug>", "description": "Update product metadata", "flags": []string{"--name", "--slug", "--description", "--published"}},
			{"path": "product publish <id|slug>", "description": "Publish product publicly"},
			{"path": "product unpublish <id|slug>", "description": "Unpublish product"},
			{"path": "product delete <id|slug>", "description": "Delete product and all variants/releases", "flags": []string{"--yes"}},
			{"path": "variant list [product]", "description": "List variants"},
			{"path": "variant create <product>", "description": "Create platform variant", "flags": []string{"--platform", "--arch", "--installer-type", "--identifier", "--name", "--min-os", "--sort-order", "--published"}},
			{"path": "variant ensure <product>", "description": "Idempotently find or create matching variant", "flags": []string{"--platform", "--arch", "--installer-type", "--identifier", "--name", "--min-os", "--sort-order", "--published"}},
			{"path": "variant update <variant-id>", "description": "Update variant", "flags": []string{"--platform", "--arch", "--installer-type", "--identifier", "--name", "--min-os", "--sort-order", "--published"}},
			{"path": "variant stats <variant-id>", "description": "Get download stats and releases for variant"},
			{"path": "variant delete <variant-id>", "description": "Delete variant and releases", "flags": []string{"--yes"}},
			{"path": "release list <product>", "description": "List releases for product", "flags": []string{"--platform", "--variant"}},
			{"path": "release parse <file>", "description": "Inspect package metadata", "flags": []string{"--local"}},
			{"path": "release upload <file>", "description": "Upload single artifact", "flags": []string{"--variant", "--product", "--platform", "--arch", "--installer-type", "--create-missing", "--version", "--build", "--channel", "--min-os", "--changelog", "--changelog-file", "--no-smart", "--dry-run"}},
			{"path": "release publish [files...]", "description": "Multi-platform batch publish with auto-detection, auto-provisioning, and dry-run", "flags": []string{"--product", "--product-name", "--description", "--version", "--build", "--channel", "--min-os", "--changelog", "--changelog-file", "--artifact", "--dir", "--manifest", "--create-missing", "--public", "--no-smart", "--dry-run"}},
			{"path": "release delete <release-id>", "description": "Delete release", "flags": []string{"--yes"}},
			{"path": "device list", "description": "List bound iOS devices", "flags": []string{"--variant", "--q", "--from", "--to", "--unregistered", "--limit", "--offset"}},
			{"path": "device register [ids...]", "description": "Register iOS devices to Apple Developer Portal", "flags": []string{"--all-unregistered", "--variant"}},
			{"path": "device apple-status", "description": "Test Apple Developer API status"},
			{"path": "device apple-list", "description": "List Apple Developer Portal devices"},
			{"path": "device export", "description": "Export iOS devices CSV", "flags": []string{"--out", "--variant", "--from", "--to"}},
			{"path": "event list", "description": "List distribution events", "flags": []string{"--type", "--variant", "--release", "--from", "--to", "--limit", "--offset"}},
			{"path": "event export", "description": "Export events, releases, or devices CSV", "flags": []string{"--kind", "--out", "--type", "--variant", "--release", "--from", "--to"}},
			{"path": "settings get", "description": "Get system settings (secrets redacted)"},
			{"path": "settings set", "description": "Update system settings (merges partial fields)", "flags": []string{"--primary-domain", "--secondary-domains", "--organization", "--storage-type", "--upload-domain", "--s3-endpoint", "--s3-bucket", "--s3-access-key", "--s3-secret-key", "--s3-public-url", "--apple-key-id", "--apple-issuer-id", "--apple-team-id", "--apple-private-key-file"}},
			{"path": "skill print", "description": "Print embedded Fenfa Agent SKILL.md", "flags": []string{"--file"}},
			{"path": "skill install", "description": "Install embedded Fenfa Agent Skill", "flags": []string{"--target", "--dir", "--force"}},
		},
	}

	a.writeJSON(schema)
	return nil
}

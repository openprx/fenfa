package config

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// Property: config.Load rejects empty or example tokens and invalid MCP primary_domain origins for arbitrary configs.
func TestPropertyConfigLoadRejectsWeakTokensAndBadMCPOrigins(t *testing.T) {
	rng := rand.New(rand.NewSource(61001))
	t.Setenv("FENFA_ADMIN_TOKEN", "")
	t.Setenv("FENFA_UPLOAD_TOKEN", "")
	t.Setenv("FENFA_PRIMARY_DOMAIN", "")
	t.Setenv("FENFA_MCP_ENABLED", "")

	placeholders := []string{"", "   ", "dev-admin-token", "dev-upload-token", "change-me"}
	for _, bad := range placeholders {
		p := filepath.Join(t.TempDir(), "cfg.json")
		raw, _ := json.Marshal(map[string]any{
			"auth": map[string]any{"admin_tokens": []string{bad}, "upload_tokens": []string{"real-upload-tok-123"}},
		})
		_ = os.WriteFile(p, raw, 0o600)
		if _, err := Load(p); err == nil {
			t.Fatalf("placeholder/empty admin token %q accepted", bad)
		}
		raw2, _ := json.Marshal(map[string]any{
			"auth": map[string]any{"admin_tokens": []string{"real-admin-tok-123"}, "upload_tokens": []string{bad}},
		})
		_ = os.WriteFile(p, raw2, 0o600)
		if _, err := Load(p); err == nil {
			t.Fatalf("placeholder/empty upload token %q accepted", bad)
		}
	}

	badOrigins := []string{"*", "ftp://example.com", "http://example.com/path", "http://example.com?a=1", "example.com", "https://", "http://user@example.com", "https://example.com#frag"}
	for i := 0; i < 40; i++ {
		badOrigins = append(badOrigins, "https://example.com/"+string(rune('a'+rng.Intn(26))))
	}
	for _, orig := range badOrigins {
		p := filepath.Join(t.TempDir(), "cfg.json")
		raw, _ := json.Marshal(map[string]any{
			"server": map[string]any{"mcp_enabled": true, "primary_domain": orig},
			"auth":   map[string]any{"admin_tokens": []string{"real-admin-tok-123"}, "upload_tokens": []string{"real-upload-tok-123"}},
		})
		_ = os.WriteFile(p, raw, 0o600)
		if _, err := Load(p); err == nil {
			t.Fatalf("invalid MCP primary_domain %q accepted", orig)
		}
	}
}

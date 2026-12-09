package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigSaveLoadAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")

	cfg := &ConfigFile{
		ActiveProfile: "prod",
		Profiles: map[string]Profile{
			"prod": {
				Server: "https://ota.example.com/",
				Token:  "prod-token",
			},
			"staging": {
				Server: "https://staging.example.com",
				Token:  "staging-token",
			},
		},
	}
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	st, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", perm)
	}

	// Clear env vars to test profile fallback
	t.Setenv("FENFA_SERVER", "")
	t.Setenv("FENFA_URL", "")
	t.Setenv("FENFA_TOKEN", "")
	t.Setenv("FENFA_PROFILE", "")

	res, err := Resolve(ResolveOptions{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Profile != "prod" || res.Server != "https://ota.example.com" || res.Token != "prod-token" {
		t.Fatalf("unexpected profile resolution: %+v", res)
	}

	// Env overrides profile
	t.Setenv("FENFA_SERVER", "http://127.0.0.1:8000/")
	t.Setenv("FENFA_TOKEN", "env-token")
	res, err = Resolve(ResolveOptions{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("Resolve env: %v", err)
	}
	if res.Server != "http://127.0.0.1:8000" || res.ServerSource != "env:FENFA_SERVER" || res.Token != "env-token" {
		t.Fatalf("unexpected env resolution: %+v", res)
	}

	// Explicit flags override env
	res, err = Resolve(ResolveOptions{
		ConfigPath: cfgPath,
		Server:     "ota.custom.dev",
		Token:      "flag-token",
	})
	if err != nil {
		t.Fatalf("Resolve flag: %v", err)
	}
	if res.Server != "https://ota.custom.dev" || res.ServerSource != "flag" || res.Token != "flag-token" {
		t.Fatalf("unexpected flag resolution: %+v", res)
	}
}

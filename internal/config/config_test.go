package config

import (
	"os"
	"testing"
)

func TestLoadRejectsUnsafeStartupConfiguration(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FENFA_UPLOAD_TOKEN", "")
	t.Setenv("FENFA_ADMIN_TOKEN", "")
	if _, err := Load(""); err == nil {
		t.Fatal("accepted missing credentials")
	}
	t.Setenv("FENFA_ADMIN_TOKEN", "change-me")
	if _, err := Load(""); err == nil {
		t.Fatal("accepted the documented legacy example token")
	}
	t.Setenv("FENFA_ADMIN_TOKEN", "test-only-admin")
	if _, err := Load(""); err != nil {
		t.Fatalf("environment-only configuration: %v", err)
	}
	if _, err := Load("missing.json"); err == nil {
		t.Fatal("ignored a missing explicitly named file")
	}
	if err := os.WriteFile("config.json", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(""); err == nil {
		t.Fatal("ignored malformed configuration in the presence of credentials")
	}
}

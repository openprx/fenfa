package handlers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openprx/fenfa/internal/store"
)

func TestPrepareSignedReleasePolicyValidation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	pkgPath := filepath.Join(tmp, "app.dmg")
	if err := os.WriteFile(pkgPath, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty signing root is a no-op.
	notarized, err := prepareSignedRelease(ctx, "", "var_12345678", "macos", pkgPath, store.SystemSettings{})
	if err != nil || notarized {
		t.Fatalf("empty root: got notarized=%v err=%v, want false, nil", notarized, err)
	}

	// Missing signing root directory fails.
	if _, err := prepareSignedRelease(ctx, filepath.Join(tmp, "does-not-exist"), "var_12345678", "macos", pkgPath, store.SystemSettings{}); err == nil {
		t.Fatal("expected error for unavailable signing directory")
	}

	// Missing variant policy.json is a no-op.
	signingDir := filepath.Join(tmp, "signing")
	if err := os.MkdirAll(signingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notarized, err = prepareSignedRelease(ctx, signingDir, "var_12345678", "macos", pkgPath, store.SystemSettings{})
	if err != nil || notarized {
		t.Fatalf("missing policy.json: got notarized=%v err=%v, want false, nil", notarized, err)
	}

	// Invalid policy JSON or platform mismatch fails.
	varDir := filepath.Join(signingDir, "var_12345678")
	if err := os.MkdirAll(varDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(varDir, "policy.json"), []byte(`{"platform":"ios"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareSignedRelease(ctx, signingDir, "var_12345678", "macos", pkgPath, store.SystemSettings{}); err == nil {
		t.Fatal("expected error for platform mismatch in policy.json")
	}

	// Unsupported platform with matching policy fails.
	if err := os.WriteFile(filepath.Join(varDir, "policy.json"), []byte(`{"platform":"windows"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareSignedRelease(ctx, signingDir, "var_12345678", "windows", pkgPath, store.SystemSettings{}); err == nil {
		t.Fatal("expected error for unsupported signing platform")
	}
}

func TestDockerfileSigningRuntimeUID(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "-u 10001 appuser") {
		t.Fatal("Dockerfile must run runtime user with UID 10001 for signing mounts")
	}
	if !strings.Contains(text, "/opt/fenfa-signing/apksigner.jar") {
		t.Fatal("Dockerfile must install apksigner.jar at /opt/fenfa-signing/apksigner.jar")
	}
}

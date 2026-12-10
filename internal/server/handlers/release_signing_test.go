package handlers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openprx/fenfa/internal/apple"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

func signingTestConfig(root string) *config.Config {
	cfg := config.Default()
	cfg.Server.SigningDir = root
	return cfg
}

func TestPrepareSignedReleasePolicyValidation(t *testing.T) {
	ctx := context.Background()
	db := openEventsTestDB(t)
	tmp := t.TempDir()
	pkgPath := filepath.Join(tmp, "app.dmg")
	if err := os.WriteFile(pkgPath, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without a policy, a macOS package only has to be notarized (TestMain's rcodesign finds a ticket).
	_, notarized, err := prepareSignedRelease(ctx, db, signingTestConfig(""), "var_12345678", "macos", pkgPath, store.SystemSettings{})
	if err != nil || !notarized {
		t.Fatalf("empty root: got notarized=%v err=%v, want true, nil", notarized, err)
	}

	// Missing signing root directory fails.
	if _, _, err := prepareSignedRelease(ctx, db, signingTestConfig(filepath.Join(tmp, "does-not-exist")), "var_12345678", "macos", pkgPath, store.SystemSettings{}); err == nil {
		t.Fatal("expected error for unavailable signing directory")
	}

	// Missing variant policy.json also only checks notarization.
	signingDir := filepath.Join(tmp, "signing")
	if err := os.MkdirAll(signingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, notarized, err = prepareSignedRelease(ctx, db, signingTestConfig(signingDir), "var_12345678", "macos", pkgPath, store.SystemSettings{})
	if err != nil || !notarized {
		t.Fatalf("missing policy.json: got notarized=%v err=%v, want true, nil", notarized, err)
	}

	// Invalid policy JSON or platform mismatch fails.
	varDir := filepath.Join(signingDir, "var_12345678")
	if err := os.MkdirAll(varDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(varDir, "policy.json"), []byte(`{"platform":"ios"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareSignedRelease(ctx, db, signingTestConfig(signingDir), "var_12345678", "macos", pkgPath, store.SystemSettings{}); err == nil {
		t.Fatal("expected error for platform mismatch in policy.json")
	}

	// Unsupported platform with matching policy fails.
	if err := os.WriteFile(filepath.Join(varDir, "policy.json"), []byte(`{"platform":"windows"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareSignedRelease(ctx, db, signingTestConfig(signingDir), "var_12345678", "windows", pkgPath, store.SystemSettings{}); err == nil {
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

func TestSigningSecretsSealAndStage(t *testing.T) {
	if _, err := sealSigningSecret(nil, teamSigningScope, "developer-id.p12", []byte("x")); err != errNoSecretKey {
		t.Fatalf("sealing without FENFA_SECRET_KEY: got %v, want errNoSecretKey", err)
	}
	key := []byte("0123456789abcdef0123456789abcdef")
	seal := func(scope, name, data string) store.SigningSecret {
		sealed, err := sealSigningSecret(key, scope, name, []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		return store.SigningSecret{Scope: scope, Name: name, Ciphertext: sealed}
	}
	swapped := seal("var_a", "key-password", "pw")
	swapped.Scope = "var_b"
	if _, err := openSigningSecret(key, swapped); err == nil {
		t.Fatal("ciphertext moved to another scope must not decrypt")
	}
	dir := filepath.Join(t.TempDir(), "materials")
	secrets := []store.SigningSecret{
		seal(teamSigningScope, "ios-distribution.p12", "p12"),
		seal(teamSigningScope, "developer-id.p12", "mac"),
		seal("var_a", "profiles/com.example.app.mobileprovision", "profile"),
	}
	if err := writeSigningMaterials(dir, key, "ios", secrets); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"distribution.p12": "p12", "profiles/com.example.app.mobileprovision": "profile"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Fatalf("%s: got %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "developer-id.p12")); !os.IsNotExist(err) {
		t.Fatal("macOS identity must not be staged for an iOS signing job")
	}
	if validSigningSecretName("var_a", "profiles/../x.mobileprovision") || validSigningSecretName(teamSigningScope, "android.keystore") {
		t.Fatal("secret names outside the allowlist must be rejected")
	}
}

// A stored Ad Hoc profile is reused only while it lists every enabled Apple
// device; otherwise devices registered after it was made could never install.
func TestProfileListsDevicesRequiresEveryEnabledDevice(t *testing.T) {
	profile := []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>` +
		`<key>ProvisionedDevices</key><array><string>00008110-000A1B2C3D4E5F6A</string></array></dict></plist>`)
	device := func(udid string) apple.Device {
		var d apple.Device
		d.Attributes.UDID = udid
		return d
	}
	if !profileListsDevices(profile, []apple.Device{device("00008110-000a1b2c3d4e5f6a")}) {
		t.Fatal("a profile listing the only enabled device must be reused, whatever the UDID case")
	}
	if profileListsDevices(profile, []apple.Device{device("00008110-000A1B2C3D4E5F6A"), device("00008120-00112233445566AA")}) {
		t.Fatal("a profile missing a newly registered device must be replaced")
	}
}

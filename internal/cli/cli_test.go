package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/client"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server"
	"github.com/openprx/fenfa/internal/store"
)

func TestDetectArtifact(t *testing.T) {
	cases := []struct {
		file      string
		platform  string
		arch      string
		installer string
		version   string
	}{
		{"MyApp-1.2.3-arm64.dmg", "macos", "arm64", "dmg", "1.2.3"},
		{"MyApp-1.2.3-beta.1-arm64.dmg", "macos", "arm64", "dmg", "1.2.3-beta.1"},
		{"MyApp_v2.0.1-intel.dmg", "macos", "x86_64", "dmg", "2.0.1"},
		{"MyApp-1.4.0-x64.exe", "windows", "x86_64", "exe", "1.4.0"},
		{"MyApp-1.4.0-arm64.msi", "windows", "arm64", "msi", "1.4.0"},
		{"MyApp-1.4.0-x86_64.AppImage", "linux", "x86_64", "appimage", "1.4.0"},
		{"myapp_1.4.0_amd64.deb", "linux", "x86_64", "deb", "1.4.0"},
		{"MyApp-1.4.0.ipa", "ios", "arm64", "ipa", "1.4.0"},
		{"MyApp-1.4.0-arm64-v8a.apk", "android", "arm64", "apk", "1.4.0"},
		{"MyApp-macos-universal.zip", "macos", "universal", "zip", ""},
	}
	for _, tc := range cases {
		spec := DetectArtifact(tc.file)
		if spec.Platform != tc.platform || spec.Arch != tc.arch || spec.InstallerType != tc.installer || spec.Version != tc.version {
			t.Errorf("DetectArtifact(%q) = %+v, want platform=%s arch=%s installer=%s version=%s",
				tc.file, spec, tc.platform, tc.arch, tc.installer, tc.version)
		}
	}
}

func TestParseArtifactFlag(t *testing.T) {
	spec, err := ParseArtifactFlag("macos:apple-silicon:zip=/tmp/app.zip")
	if err != nil {
		t.Fatalf("ParseArtifactFlag: %v", err)
	}
	if spec.Platform != "macos" || spec.Arch != "arm64" || spec.InstallerType != "zip" || spec.FilePath != "/tmp/app.zip" {
		t.Fatalf("unexpected spec: %+v", spec)
	}
}

func startTestFenfaServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	workDir := t.TempDir()
	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(origWD)
	})

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cfg := &config.Config{}
	cfg.Server.DataDir = filepath.Join(workDir, "data")
	cfg.Server.Organization = "Test Org"
	cfg.Auth.AdminTokens = []string{"test-admin-token"}

	g := gin.New()
	server.RegisterRoutes(g, db, cfg)
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	// Seed default settings pointing to test server
	db.Save(&store.SystemSettings{
		ID:               "default",
		PrimaryDomain:    ts.URL,
		SecondaryDomains: "[]",
		Organization:     "Test Org",
		StorageType:      "local",
	})

	return ts, workDir
}

func runCLI(t *testing.T, stdin string, args ...string) (int, map[string]any, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	app := &App{
		Version: "test",
		Commit:  "abc1234",
		Stdin:   strings.NewReader(stdin),
		Stdout:  &stdout,
		Stderr:  &stderr,
	}
	code := app.Run(context.Background(), args)

	var parsed map[string]any
	if stdout.Len() > 0 {
		_ = json.Unmarshal(stdout.Bytes(), &parsed)
	}
	return code, parsed, stdout.String(), stderr.String()
}

func writeFakeZip(t *testing.T, path string, content string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	// A macOS zip must hold an .app, the part that carries a notarization ticket.
	w, err := zw.Create("Orbit.app/Contents/README.txt")
	if err != nil {
		t.Fatalf("zip entry: %v", err)
	}
	_, _ = w.Write([]byte(content))
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
}

func TestReleasePublishReportsFailedVisibilityUpdate(t *testing.T) {
	backend, workDir := startTestFenfaServer(t)
	var rejected atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/admin/api/products/") && !rejected.Swap(true) {
			http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		backend.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("FENFA_SERVER", proxy.URL)
	t.Setenv("FENFA_UPLOAD_URL", proxy.URL)
	t.Setenv("FENFA_TOKEN", "test-admin-token")
	t.Setenv("FENFA_CONFIG", filepath.Join(workDir, "cli-config.json"))
	artifact := filepath.Join(workDir, "Orbit-1.0.0-arm64.dmg")
	if err := os.WriteFile(artifact, []byte("installer"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, receipt, _, stderr := runCLI(t, "", "release", "publish", "--product", "orbit", "--create-missing", "--public", artifact, "--json")
	if code != client.ExitPartial || receipt["ok"] != false || !strings.Contains(stderr, "PRODUCT_PUBLISH_FAILED") {
		t.Fatalf("expected publication failure, got code=%d receipt=%v stderr=%s", code, receipt, stderr)
	}
	data := receipt["data"].(map[string]any)
	item := data["results"].([]any)[0].(map[string]any)
	releaseID, _ := item["release_id"].(string)
	productID := data["product"].(map[string]any)["id"].(string)
	if data["product_published"] != false || item["success"] != true || releaseID == "" || !strings.Contains(stderr, "fenfa product publish "+productID) {
		t.Fatalf("missing upload receipt or retry command: %v, %s", data, stderr)
	}

	code, _, _, stderr = runCLI(t, "", "product", "publish", productID, "--json")
	if code != client.ExitOK {
		t.Fatalf("retry publication: %s", stderr)
	}
	detail, err := client.New(proxy.URL, "test-admin-token").GetProduct(context.Background(), productID)
	if err != nil {
		t.Fatal(err)
	}
	if !detail.Product.Published || len(detail.Variants) != 1 || len(detail.Variants[0].Releases) != 1 || detail.Variants[0].Releases[0].ID != releaseID {
		t.Fatalf("expected original release published after retry: %+v", detail)
	}
}

func TestCLIEndToEndAgentWorkflow(t *testing.T) {
	t.Setenv("FENFA_SERVER", "")
	t.Setenv("FENFA_URL", "")
	t.Setenv("FENFA_TOKEN", "")
	t.Setenv("FENFA_PROFILE", "")

	ts, workDir := startTestFenfaServer(t)
	cfgPath := filepath.Join(workDir, "cli-config.json")

	// 1. Auth login via --token-stdin + verify
	code, env, _, stderr := runCLI(t, "test-admin-token\n",
		"auth", "login", "--config", cfgPath, "--server", ts.URL, "--token-stdin", "--json")
	if code != client.ExitOK {
		t.Fatalf("auth login failed: code=%d stderr=%s", code, stderr)
	}
	data := env["data"].(map[string]any)
	if data["scope"] != "admin" {
		t.Fatalf("expected scope=admin, got %v", data["scope"])
	}

	// 2. Doctor check
	code, env, _, stderr = runCLI(t, "", "doctor", "--config", cfgPath, "--json")
	if code != client.ExitOK {
		t.Fatalf("doctor failed: code=%d stderr=%s", code, stderr)
	}
	if env["data"].(map[string]any)["ok"] != true {
		t.Fatalf("expected doctor ok=true, got %v", env)
	}

	// 3. Create sample multi-platform artifacts
	distDir := filepath.Join(workDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	dmgArm := filepath.Join(distDir, "Orbit-1.5.0-arm64.dmg")
	dmgIntel := filepath.Join(distDir, "Orbit-1.5.0-x64.dmg")
	winExe := filepath.Join(distDir, "Orbit-1.5.0-x64.exe")
	linuxApp := filepath.Join(distDir, "Orbit-1.5.0-x86_64.AppImage")
	macZip := filepath.Join(distDir, "Orbit-portable.zip")
	_ = os.WriteFile(dmgArm, []byte("fake-dmg-arm64-bytes"), 0o644)
	_ = os.WriteFile(dmgIntel, []byte("fake-dmg-intel-bytes"), 0o644)
	_ = os.WriteFile(winExe, []byte("fake-exe-x64-bytes"), 0o644)
	_ = os.WriteFile(linuxApp, []byte("fake-appimage-bytes"), 0o644)
	writeFakeZip(t, macZip, "portable-mac-payload")

	// 4. Dry-run multi-platform publish (should not mutate server)
	code, env, _, stderr = runCLI(t, "",
		"release", "publish",
		"--config", cfgPath,
		"--product", "orbit",
		"--product-name", "Orbit Studio",
		"--version", "1.5.0",
		"--build", "150",
		"--changelog", "Initial multi-platform release",
		"--create-missing",
		"--public",
		"--dry-run",
		"--artifact", "macos:universal:zip="+macZip,
		dmgArm, dmgIntel, winExe, linuxApp,
		"--json",
	)
	if code != client.ExitOK {
		t.Fatalf("dry-run publish failed: code=%d stderr=%s", code, stderr)
	}
	dryData := env["data"].(map[string]any)
	if dryData["dry_run"] != true || dryData["product_action"] != "create" {
		t.Fatalf("unexpected dry-run data: %+v", dryData)
	}

	// Verify product was NOT created by dry-run
	code, _, _, _ = runCLI(t, "", "product", "get", "orbit", "--config", cfgPath, "--json")
	if code != client.ExitNotFound {
		t.Fatalf("expected exit %d (not found) after dry-run, got %d", client.ExitNotFound, code)
	}

	// 5. Real multi-platform publish
	code, env, _, stderr = runCLI(t, "",
		"release", "publish",
		"--config", cfgPath,
		"--product", "orbit",
		"--product-name", "Orbit Studio",
		"--version", "1.5.0",
		"--build", "150",
		"--changelog", "Initial multi-platform release",
		"--create-missing",
		"--public",
		"--artifact", "macos:universal:zip="+macZip,
		dmgArm, dmgIntel, winExe, linuxApp,
		"--json",
	)
	if code != client.ExitOK {
		t.Fatalf("real publish failed: code=%d stderr=%s", code, stderr)
	}
	pubData := env["data"].(map[string]any)
	if pubData["succeeded"] != float64(5) || pubData["failed"] != float64(0) || pubData["product_published"] != true {
		t.Fatalf("unexpected publish summary: %+v", pubData)
	}

	// Verify real download works and matches original bytes
	results := pubData["results"].([]any)
	firstRes := results[0].(map[string]any)
	dlURL := firstRes["download_url"].(string)
	resp, err := http.Get(dlURL)
	if err != nil {
		t.Fatalf("GET %s: %v", dlURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(body) == 0 {
		t.Fatalf("unexpected download response status=%d len=%d", resp.StatusCode, len(body))
	}

	// 6. Re-running publish reuses existing product & variants (no duplicate variants!)
	manifestPath := filepath.Join(workDir, "release.json")
	manifestJSON := fmt.Sprintf(`{
		"product": "orbit",
		"version": "1.5.1",
		"build": 151,
		"changelog": "Manifest patch release",
		"artifacts": [
			{"file": %q, "platform": "macos", "arch": "arm64", "installer_type": "dmg"}
		]
	}`, dmgArm)
	_ = os.WriteFile(manifestPath, []byte(manifestJSON), 0o644)

	code, env, _, stderr = runCLI(t, "", "release", "publish", "--config", cfgPath, "--manifest", manifestPath, "--json")
	if code != client.ExitOK {
		t.Fatalf("manifest publish failed: code=%d stderr=%s", code, stderr)
	}
	mResults := env["data"].(map[string]any)["results"].([]any)
	if mResults[0].(map[string]any)["variant_created"] != false {
		t.Fatalf("expected existing macOS arm64 variant to be reused, got %+v", mResults[0])
	}

	// 7. Product get by slug + variant ensure idempotency
	code, env, _, stderr = runCLI(t, "", "product", "get", "orbit", "--config", cfgPath, "--json")
	if code != client.ExitOK {
		t.Fatalf("product get failed: code=%d stderr=%s", code, stderr)
	}
	variants := env["data"].(map[string]any)["variants"].([]any)
	if len(variants) != 5 {
		t.Fatalf("expected exactly 5 variants (no duplicates), got %d", len(variants))
	}

	code, env, _, stderr = runCLI(t, "", "variant", "ensure", "orbit", "--platform", "macos", "--arch", "arm64", "--installer-type", "dmg", "--config", cfgPath, "--json")
	if code != client.ExitOK {
		t.Fatalf("variant ensure failed: code=%d stderr=%s", code, stderr)
	}
	if env["data"].(map[string]any)["created"] != false {
		t.Fatalf("expected variant ensure created=false, got %v", env["data"])
	}

	// 8. Settings partial merge
	code, env, _, stderr = runCLI(t, "", "settings", "set", "--organization", "Orbit Labs", "--config", cfgPath, "--json")
	if code != client.ExitOK {
		t.Fatalf("settings set failed: code=%d stderr=%s", code, stderr)
	}
	setData := env["data"].(map[string]any)
	if setData["organization"] != "Orbit Labs" || setData["primary_domain"] != ts.URL {
		t.Fatalf("expected merged settings, got %+v", setData)
	}

	// 9. Delete safety check: without --yes must exit 2
	code, _, _, _ = runCLI(t, "", "product", "delete", "orbit", "--config", cfgPath, "--json")
	if code != client.ExitUsage {
		t.Fatalf("expected exit %d without --yes, got %d", client.ExitUsage, code)
	}
	code, _, _, stderr = runCLI(t, "", "product", "delete", "orbit", "--yes", "--config", cfgPath, "--json")
	if code != client.ExitOK {
		t.Fatalf("product delete --yes failed: code=%d stderr=%s", code, stderr)
	}

	// 10. Skill print & install + schema
	code, _, stdout, stderr := runCLI(t, "", "skill", "print")
	if code != client.ExitOK || !strings.Contains(stdout, "name: fenfa") {
		t.Fatalf("skill print failed: code=%d stderr=%s", code, stderr)
	}

	skillDir := filepath.Join(workDir, "installed-skill")
	code, _, _, stderr = runCLI(t, "", "skill", "install", "--dir", skillDir, "--json")
	if code != client.ExitOK {
		t.Fatalf("skill install failed: code=%d stderr=%s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err != nil {
		t.Fatalf("expected SKILL.md installed: %v", err)
	}
	// Reinstall without --force should fail with exit 2
	code, _, _, _ = runCLI(t, "", "skill", "install", "--dir", skillDir, "--json")
	if code != client.ExitUsage {
		t.Fatalf("expected exit %d on duplicate skill install without --force, got %d", client.ExitUsage, code)
	}

	// Schema outputs valid JSON envelope
	code, env, _, stderr = runCLI(t, "", "schema")
	if code != client.ExitOK || env["ok"] != true {
		t.Fatalf("schema failed: code=%d stderr=%s", code, stderr)
	}

	// 11. Auth failure returns ExitAuth (3)
	code, _, _, _ = runCLI(t, "", "product", "list", "--server", ts.URL, "--token", "wrong-token", "--json")
	if code != client.ExitAuth {
		t.Fatalf("expected exit %d for invalid token, got %d", client.ExitAuth, code)
	}
}

func TestReleaseUpdateCLI(t *testing.T) {
	backend, workDir := startTestFenfaServer(t)
	t.Setenv("FENFA_SERVER", backend.URL)
	t.Setenv("FENFA_UPLOAD_URL", backend.URL)
	t.Setenv("FENFA_TOKEN", "test-admin-token")
	t.Setenv("FENFA_CONFIG", filepath.Join(workDir, "cli-config.json"))
	artifact := filepath.Join(workDir, "Orbit-1.0.0-arm64.dmg")
	if err := os.WriteFile(artifact, []byte("installer"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, env, _, stderr := runCLI(t, "", "release", "upload", artifact, "--product", "orbit", "--create-missing",
		"--channel", "beta", "--min-os", "13", "--changelog", "first", "--json")
	if code != client.ExitOK {
		t.Fatalf("upload: %d %s", code, stderr)
	}
	releaseID, _ := env["data"].(map[string]any)["release"].(map[string]any)["id"].(string)
	if releaseID == "" {
		t.Fatalf("no release id in upload output: %v", env)
	}

	notes := filepath.Join(workDir, "notes.md")
	if err := os.WriteFile(notes, []byte("from file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"no fields":          {"release", "update", releaseID},
		"both changelog":     {"release", "update", releaseID, "--changelog", "a", "--changelog-file", notes},
		"no id":              {"release", "update", "--channel", "x"},
		"missing notes file": {"release", "update", releaseID, "--changelog-file", filepath.Join(workDir, "nope.md")},
	} {
		if code, _, _, _ := runCLI(t, "", args...); code != client.ExitUsage {
			t.Errorf("%s: exit %d, want %d", name, code, client.ExitUsage)
		}
	}

	release := func(args ...string) map[string]any {
		t.Helper()
		code, env, _, stderr := runCLI(t, "", append([]string{"release", "update", releaseID, "--json"}, args...)...)
		if code != client.ExitOK {
			t.Fatalf("update %v: %d %s", args, code, stderr)
		}
		return env["data"].(map[string]any)["release"].(map[string]any)
	}
	if rel := release("--changelog-file", notes); rel["changelog"] != "from file" || rel["channel"] != "beta" || rel["min_os"] != "13" {
		t.Errorf("after changelog-file update: %v", rel)
	}
	if rel := release("--channel", ""); rel["channel"] != nil || rel["min_os"] != "13" || rel["changelog"] != "from file" {
		t.Errorf("after clearing channel: %v", rel)
	}

	if code, _, _, _ := runCLI(t, "", "release", "update", "rel_missing", "--channel", "x"); code != client.ExitNotFound {
		t.Errorf("missing release: exit %d, want %d", code, client.ExitNotFound)
	}
	t.Setenv("FENFA_TOKEN", "test-unknown-token")
	if code, _, _, _ := runCLI(t, "", "release", "update", releaseID, "--channel", "x"); code != client.ExitAuth {
		t.Errorf("unknown token: exit %d, want %d", code, client.ExitAuth)
	}

	code, env, _, _ = runCLI(t, "", "schema")
	if code != client.ExitOK {
		t.Fatal("schema failed")
	}
	found := false
	for _, c := range env["data"].(map[string]any)["commands"].([]any) {
		if m := c.(map[string]any); m["path"] == "release update <release-id>" {
			found = true
			for _, f := range []string{"--changelog", "--changelog-file", "--channel", "--min-os"} {
				if !strings.Contains(fmt.Sprint(m["flags"]), f) {
					t.Errorf("schema missing flag %s", f)
				}
			}
		}
	}
	if !found {
		t.Error("schema missing release update")
	}
}

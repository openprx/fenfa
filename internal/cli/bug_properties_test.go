package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/openprx/fenfa/internal/client"
	"github.com/openprx/fenfa/internal/server/handlers"
)

// Property 1: extractGlobalFlags NEVER steals values belonging to subcommand value flags (e.g. --description -q, --changelog --json).
func TestPropertyExtractGlobalFlagsNeverStealsSubcommandValues(t *testing.T) {
	rng := rand.New(rand.NewSource(91001))
	globalTokens := []string{"-q", "--quiet", "-j", "--json", "-h", "--help", "--token", "--server"}
	valFlags := []string{"--name", "--description", "--changelog", "--slug", "--q", "--channel", "--min-os", "--version"}

	for i := 0; i < 200; i++ {
		vf := valFlags[rng.Intn(len(valFlags))]
		gt := globalTokens[rng.Intn(len(globalTokens))]
		app := NewApp("test", "dev")
		rest, err := app.extractGlobalFlags([]string{"product", "update", "prd_1", vf, gt})
		if err != nil {
			t.Fatalf("iter %d (%s %s): unexpected err %v", i, vf, gt, err)
		}
		if app.Global.Quiet || app.Global.JSON || app.Global.Help || app.Global.Token != "" || app.Global.Server != "" {
			t.Fatalf("iter %d (%s %s): global flag wrongly toggled: %+v", i, vf, gt, app.Global)
		}
		if len(rest) != 5 || rest[3] != vf || rest[4] != gt {
			t.Fatalf("iter %d (%s %s): rest corrupted: %v", i, vf, gt, rest)
		}
	}
}

// Property 2: optionalIntFlag accepts exact integers and rejects any trailing non-numeric garbage.
func TestPropertyOptionalIntFlagStrictParsing(t *testing.T) {
	rng := rand.New(rand.NewSource(91002))
	for i := 0; i < 150; i++ {
		var f optionalIntFlag
		n := rng.Intn(20000) - 10000
		if err := f.Set(strings.Repeat(" ", rng.Intn(2)) + intToStr(n)); err != nil || !f.set || f.value != n {
			t.Fatalf("valid int %d rejected: err=%v flag=%+v", n, err, f)
		}
		var bad optionalIntFlag
		garbage := intToStr(n) + []string{"abc", ".5", "px", " 1", "x"}[rng.Intn(5)]
		if err := bad.Set(garbage); err == nil {
			t.Fatalf("trailing garbage %q wrongly accepted as %d", garbage, bad.value)
		}
	}
}

func intToStr(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Property 3: ParseArtifactFlag preserves paths containing '=' and handles uppercase extensions cleanly.
func TestPropertyParseArtifactFlagPathsWithEqualsAndUppercaseExt(t *testing.T) {
	cases := []struct {
		raw      string
		wantPath string
		wantPlat string
		wantExt  string
	}{
		{"/tmp/build=123/MyApp-1.2.3-ARM64.DMG", "/tmp/build=123/MyApp-1.2.3-ARM64.DMG", "macos", "dmg"},
		{"macos:arm64=/tmp/dir=1/App-2.0.0.DMG", "/tmp/dir=1/App-2.0.0.DMG", "macos", "dmg"},
		{"ios=/tmp/v=1/App.IPA", "/tmp/v=1/App.IPA", "ios", "ipa"},
		{"android=/tmp/v=2/App.APK", "/tmp/v=2/App.APK", "android", "apk"},
		{"linux:x86_64:tar.gz=/tmp/a=b/App.TAR.GZ", "/tmp/a=b/App.TAR.GZ", "linux", "tar.gz"},
	}
	for _, tc := range cases {
		spec, err := ParseArtifactFlag(tc.raw)
		if err != nil {
			t.Fatalf("ParseArtifactFlag(%q) err: %v", tc.raw, err)
		}
		if spec.FilePath != tc.wantPath || spec.Platform != tc.wantPlat || spec.InstallerType != tc.wantExt {
			t.Fatalf("ParseArtifactFlag(%q) = %+v, want path=%q plat=%q inst=%q", tc.raw, spec, tc.wantPath, tc.wantPlat, tc.wantExt)
		}
	}
}

// Property 4: Client.ParseApp sends multipart field "app_file" and round-trips against live ParseAppInfo() handler;
// ProvisioningProfile JSON tags match server payload; 422 SIGNING_FAILED maps to ExitGeneral (1), not ExitUsage (2).
func TestPropertyClientServerContractParity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/admin/api/parse-app", handlers.ParseAppInfo())
	r.GET("/admin/api/upload-config", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"storage_type": "local"}})
	})
	ts := httptest.NewServer(r)
	defer ts.Close()

	// Build minimal valid IPA on disk
	ipaPath := filepath.Join(t.TempDir(), "Demo.ipa")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("Payload/Demo.app/Info.plist")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.example.demo</string>
  <key>CFBundleShortVersionString</key><string>3.2.1</string>
  <key>CFBundleVersion</key><string>42</string>
  <key>CFBundleDisplayName</key><string>Demo</string>
  <key>MinimumOSVersion</key><string>17.0</string>
</dict></plist>`))
	_ = zw.Close()
	if err := os.WriteFile(ipaPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write ipa: %v", err)
	}

	c := client.New(ts.URL, "tok")
	parsed, err := c.ParseApp(context.Background(), ipaPath)
	if err != nil {
		t.Fatalf("Client.ParseApp round-trip failed: %v", err)
	}
	if parsed["bundle_id"] != "com.example.demo" || parsed["version"] != "3.2.1" {
		t.Fatalf("unexpected ParseApp payload: %+v", parsed)
	}

	// ProvisioningProfile JSON field parity
	rawProf := `{"uuid":"u1","name":"AdHoc","team_id":"T1","team_name":"Team","bundle_id":"com.example.demo","profile_type":"ad-hoc","provisions_all_devices":true,"expiration_date":"2027-01-01T00:00:00Z","device_count":3}`
	var prof client.ProvisioningProfile
	if err := json.Unmarshal([]byte(rawProf), &prof); err != nil {
		t.Fatalf("unmarshal profile: %v", err)
	}
	if !prof.AllDevices || prof.ExpiryDate != "2027-01-01T00:00:00Z" || prof.BundleIDMatch != "com.example.demo" || prof.DeviceCount != 3 {
		t.Fatalf("ProvisioningProfile JSON tag mismatch: %+v", prof)
	}

	// Exit code mapping for 422 SIGNING_FAILED
	signErr := &client.APIError{StatusCode: http.StatusUnprocessableEntity, Code: "SIGNING_FAILED", Message: "signing failed"}
	if signErr.ExitCode() != client.ExitGeneral {
		t.Fatalf("422 SIGNING_FAILED exit code = %d, want %d", signErr.ExitCode(), client.ExitGeneral)
	}
}

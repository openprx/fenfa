package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

func openRuntimeTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

func seedRuntimeVariantFixture(t *testing.T, db *gorm.DB, platform string) (store.Product, store.Variant, store.Release) {
	t.Helper()

	product := store.Product{
		ID:        "prd_runtime_" + platform,
		Slug:      "runtime-" + platform,
		Name:      "Runtime " + strings.ToUpper(platform),
		Published: true,
	}
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}

	variant := store.Variant{
		ID:            "var_runtime_" + platform,
		ProductID:     product.ID,
		Platform:      platform,
		Identifier:    "com.example." + platform,
		DisplayName:   product.Name,
		InstallerType: map[string]string{"ios": "ipa", "windows": "msi"}[platform],
		Published:     true,
	}
	if err := db.Create(&variant).Error; err != nil {
		t.Fatalf("create variant: %v", err)
	}

	ext := ".bin"
	switch platform {
	case "ios":
		ext = ".ipa"
	case "windows":
		ext = ".msi"
	}

	release := store.Release{
		ID:          "rel_runtime_" + platform,
		VariantID:   variant.ID,
		Version:     "1.0.0",
		Build:       1,
		FileExt:     ext,
		StoragePath: filepath.ToSlash(filepath.Join("uploads", product.ID, variant.ID, "rel_runtime_"+platform, "app"+ext)),
		CreatedAt:   time.Now(),
	}
	if err := db.Create(&release).Error; err != nil {
		t.Fatalf("create release: %v", err)
	}

	return product, variant, release
}

func TestDownloadUsesVariantProductWhenLegacyAppIDIsEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openRuntimeTestDB(t)
	_, _, release := seedRuntimeVariantFixture(t, db, "windows")

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	fullPath := filepath.Join(tmp, release.StoragePath)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("mkdir all: %v", err)
	}
	if err := os.WriteFile(fullPath, []byte("runtime"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	rr := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rr)
	c.Request = httptest.NewRequest(http.MethodGet, "/d/"+release.ID, nil)
	c.Params = gin.Params{{Key: "releaseID", Value: release.ID}}

	Download(db, config.Default())(c)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rr.Code, rr.Body.String())
	}
	var event store.Event
	if err := db.Where("type = ? AND release_id = ?", "download", release.ID).Take(&event).Error; err != nil {
		t.Fatalf("load download event: %v", err)
	}
	if event.VariantID != release.VariantID {
		t.Fatalf("expected download event variant_id %q, got %q", release.VariantID, event.VariantID)
	}
}

func TestDownloadDoesNotCountMissingFileAsDownload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openRuntimeTestDB(t)
	_, _, release := seedRuntimeVariantFixture(t, db, "windows")

	rr := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rr)
	c.Request = httptest.NewRequest(http.MethodGet, "/d/"+release.ID, nil)
	c.Params = gin.Params{{Key: "releaseID", Value: release.ID}}

	Download(db, config.Default())(c)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d body=%s", rr.Code, rr.Body.String())
	}

	var refreshed store.Release
	if err := db.Where("id = ?", release.ID).First(&refreshed).Error; err != nil {
		t.Fatalf("reload release: %v", err)
	}
	if refreshed.DownloadCount != 0 {
		t.Fatalf("expected download_count to remain 0, got %d", refreshed.DownloadCount)
	}

	var count int64
	if err := db.Model(&store.Event{}).Where("type = ? AND release_id = ?", "download", release.ID).Count(&count).Error; err != nil {
		t.Fatalf("count download events: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected no download events for missing file, got %d", count)
	}
}

func TestIOSManifestUsesVariantIdentifierAndProductName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openRuntimeTestDB(t)
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://download.example.com"
	product, variant, release := seedRuntimeVariantFixture(t, db, "ios")

	rr := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rr)
	req := httptest.NewRequest(http.MethodGet, "/ios/"+release.ID+"/manifest.plist", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)")
	c.Request = req
	c.Params = gin.Params{{Key: "releaseID", Value: release.ID}}

	IOSManifest(db, cfg)(c)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), variant.Identifier) {
		t.Fatalf("expected manifest to include variant identifier, body=%s", rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), product.Name) {
		t.Fatalf("expected manifest to include product name, body=%s", rr.Body.String())
	}
}

func TestUDIDRegistrationReusesDeviceAcrossProducts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openRuntimeTestDB(t)
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://download.example.com"
	product, variant, release := seedRuntimeVariantFixture(t, db, "ios")
	secondProduct, secondVariant, secondRelease := seedRuntimeVariantFixture(t, db, "windows")
	if err := db.Model(&secondVariant).Update("platform", "ios").Error; err != nil {
		t.Fatal(err)
	}
	for _, profile := range []store.ProvisioningProfile{
		{ID: "profile_first", ReleaseID: release.ID, ProvisionedDevices: `["ABC-123"]`},
		{ID: "profile_second", ReleaseID: secondRelease.ID, ProvisionedDevices: `["ABC-456"]`},
	} {
		if err := db.Create(&profile).Error; err != nil {
			t.Fatal(err)
		}
	}

	r := gin.New()
	r.GET("/udid/profile.mobileconfig", UDIDProfile(db, cfg))
	r.POST("/udid/callback", UDIDCallback(db, cfg))
	r.GET("/udid/status", UDIDStatus(db))
	r.PATCH("/devices/:id", AdminRenameIOSDevice(db))

	request := func(method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Proto", "https")
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr
	}

	body := `<?xml version="1.0"?><plist><dict><key>UDID</key><string>ABC-123</string><key>PRODUCT</key><string>iPhone15,3</string><key>VERSION</key><string>17.4</string><key>DEVICE_NAME</key><string>Test iPhone</string></dict></plist>`
	enroll := func(target store.Variant, build store.Release, slug string) (*http.Cookie, string) {
		t.Helper()
		rr := request(http.MethodGet, "/udid/profile.mobileconfig?variant="+target.ID+"&release="+build.ID, "")
		cookies := rr.Result().Cookies()
		if rr.Code != 200 || len(cookies) != 1 || cookies[0].Name != pendingDeviceCookie || !cookies[0].Secure || !cookies[0].HttpOnly {
			t.Fatalf("invalid registration response: %d", rr.Code)
		}
		var registration store.UDIDNonce
		if err := db.Take(&registration, "browser_token_hash = ?", deviceTokenHash(cookies[0].Value)).Error; err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(rr.Body.String(), cfg.GetBundleIDPrefix()+".profile-service") || strings.Contains(rr.Body.String(), cookies[0].Value) {
			t.Fatal("profile must use the site identifier and exclude the browser token")
		}
		rr = request(http.MethodPost, "/udid/callback?nonce="+registration.Nonce+"&variant=ignored", body)
		location := rr.Header().Get("Location")
		if rr.Code != 301 || !strings.Contains(location, "/products/"+slug) || !strings.Contains(location, "variant="+target.ID) {
			t.Fatalf("invalid callback redirect: %d %s", rr.Code, location)
		}
		return cookies[0], registration.Nonce
	}

	pending, nonce := enroll(variant, release, product.Slug)
	var binding store.DeviceAppBinding
	if err := db.Where("variant_id = ?", variant.ID).Take(&binding).Error; err != nil {
		t.Fatalf("expected variant binding: %v", err)
	}
	firstStatus := "/udid/status?variant=" + variant.ID + "&release=" + release.ID
	secondStatus := "/udid/status?variant=" + secondVariant.ID + "&release=" + secondRelease.ID
	checkStatus := func(rr *httptest.ResponseRecorder, bound bool, eligibility string) {
		t.Helper()
		if rr.Code != 200 || !strings.Contains(rr.Body.String(), fmt.Sprintf(`"bound":%t`, bound)) ||
			!strings.Contains(rr.Body.String(), `"eligibility":"`+eligibility+`"`) {
			t.Fatalf("unexpected status %d: %s", rr.Code, rr.Body.String())
		}
	}
	checkStatus(request(http.MethodGet, firstStatus+"&nonce="+nonce, ""), false, "unknown")
	rr := request(http.MethodGet, firstStatus, "", pending)
	checkStatus(rr, true, "eligible")
	cookies := rr.Result().Cookies()
	if len(cookies) != 2 || cookies[0].Name != registeredDeviceCookie || cookies[0].MaxAge < 86400 {
		t.Fatal("completed registration must issue a lasting site cookie")
	}
	checkStatus(request(http.MethodGet, secondStatus, "", cookies[0]), true, "unavailable")
	if err := db.Model(&store.ProvisioningProfile{}).Where("release_id = ?", secondRelease.ID).
		Update("provisioned_devices", `["ABC-123"]`).Error; err != nil {
		t.Fatal(err)
	}
	checkStatus(request(http.MethodGet, secondStatus, "", cookies[0]), true, "eligible")
	if err := db.Model(&store.ProvisioningProfile{}).Where("release_id = ?", secondRelease.ID).
		Update("provisions_all_devices", true).Error; err != nil {
		t.Fatal(err)
	}
	checkStatus(request(http.MethodGet, secondStatus, ""), false, "eligible")

	if err := db.Model(&store.IOSDevice{}).Where("id = ?", binding.DeviceID).Update("apple_registered", true).Error; err != nil {
		t.Fatal(err)
	}
	renamePath := "/devices/" + binding.DeviceID
	if rr := request(http.MethodPatch, renamePath, `{"device_name":"   "}`); rr.Code != 400 {
		t.Fatalf("empty name: got %d", rr.Code)
	}
	if rr := request(http.MethodPatch, renamePath, `{"device_name":" QA iPad "}`); rr.Code != 200 {
		t.Fatalf("rename: got %d %s", rr.Code, rr.Body.String())
	}
	enroll(secondVariant, secondRelease, secondProduct.Slug)
	var device store.IOSDevice
	if err := db.First(&device, "id = ?", binding.DeviceID).Error; err != nil || device.DeviceName != "QA iPad" || !device.AppleRegistered {
		t.Fatalf("registration must preserve the local name and Apple status: %v", err)
	}
}

func TestUDIDStatusScopesUsedNonceToVariant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openRuntimeTestDB(t)
	_, variant, _ := seedRuntimeVariantFixture(t, db, "ios")
	_, otherVariant, _ := seedRuntimeVariantFixture(t, db, "windows")
	otherVariant.ID = "var_runtime_ios_other"
	otherVariant.Platform = "ios"
	otherVariant.Identifier = "com.example.ios.other"
	otherVariant.ProductID = variant.ProductID
	otherVariant.InstallerType = "ipa"
	if err := db.Create(&otherVariant).Error; err != nil {
		t.Fatalf("create other variant: %v", err)
	}

	nonce := store.UDIDNonce{
		Nonce:     "nonce_scope",
		VariantID: variant.ID,
		Used:      true,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	if err := db.Create(&nonce).Error; err != nil {
		t.Fatalf("create nonce: %v", err)
	}

	assertStatus := func(targetVariantID string, expected bool) {
		t.Helper()
		rr := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rr)
		c.Request = httptest.NewRequest(http.MethodGet, "/udid/status?nonce="+nonce.Nonce+"&variant="+targetVariantID, nil)

		UDIDStatus(db)(c)

		if rr.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", rr.Code, rr.Body.String())
		}
		if expected && !strings.Contains(rr.Body.String(), `"bound":true`) {
			t.Fatalf("expected bound=true for variant %q, body=%s", targetVariantID, rr.Body.String())
		}
		if !expected && !strings.Contains(rr.Body.String(), `"bound":false`) {
			t.Fatalf("expected bound=false for variant %q, body=%s", targetVariantID, rr.Body.String())
		}
	}

	assertStatus(variant.ID, true)
	assertStatus(otherVariant.ID, false)
}

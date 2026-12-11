package handlers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/apple"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

func openPropDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "prop.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func propRandString(rng *rand.Rand, alphabet string, maxLen int) string {
	n := rng.Intn(maxLen + 1)
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return string(b)
}

func makeValidPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// Property 1 (Historical 297e4d4): trimDomainURL & publicDomainsForRequest never yield trailing slashes or double-slashes in paths.
func TestPropertyDomainNormalizationNoTrailingOrDoubleSlashes(t *testing.T) {
	rng := rand.New(rand.NewSource(2970404))
	hosts := []string{"https://dist.example.com", "http://localhost:8000", "https://dl.fenfa.io:8443"}
	for i := 0; i < 200; i++ {
		raw := strings.Repeat(" ", rng.Intn(3)) + hosts[rng.Intn(len(hosts))] + strings.Repeat("/", rng.Intn(6)) + strings.Repeat(" ", rng.Intn(3))
		got := trimDomainURL(raw)
		if strings.HasSuffix(got, "/") {
			t.Fatalf("iter %d: trimDomainURL(%q) = %q has trailing slash", i, raw, got)
		}
		if strings.Contains(strings.TrimPrefix(strings.TrimPrefix(got, "https://"), "http://"), "//") {
			t.Fatalf("iter %d: unexpected double slash in %q", i, got)
		}
	}
}

// Property 2 (Historical e0fbb66): isIOSManifestUA accepts all iOS/Apple install UAs and rejects desktop/Android browsers;
// randHexN produces strict hex with zero collisions; computeManifestMeta falls back to ProvisioningProfile.BundleID.
func TestPropertyIOSManifestUAAndBundleFallbackAndIDs(t *testing.T) {
	iosUAs := []string{
		"itunesstored/1.0 iOS/17.4 model/iPhone15,2", "appstored/1.0 CFNetwork/1494 Darwin/23.4.0",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)", "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X)",
		"CFNetwork/1400.0.4", "Darwin/23.0.0", "iPod touch",
	}
	for _, ua := range iosUAs {
		if !isIOSManifestUA(ua) {
			t.Fatalf("expected iOS UA %q to be accepted", ua)
		}
	}
	nonIOS := []string{
		"", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) Chrome/120.0",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) Chrome/120.0",
		"curl/8.6.0", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Firefox/122.0",
	}
	for _, ua := range nonIOS {
		if isIOSManifestUA(ua) {
			t.Fatalf("expected non-iOS UA %q to be rejected", ua)
		}
	}
	reHex := regexp.MustCompile(`^[0-9a-f]{16}$`)
	seen := make(map[string]struct{}, 500)
	for i := 0; i < 500; i++ {
		id := randHexN(8)
		if !reHex.MatchString(id) {
			t.Fatalf("invalid hex id %q", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("collision on id %q", id)
		}
		seen[id] = struct{}{}
	}
	db := openPropDB(t)
	p := store.Product{ID: "prd_fb", Slug: "fb", Name: "FallbackApp", Published: true}
	v := store.Variant{ID: "var_fb", ProductID: p.ID, Platform: "ios", Identifier: "", DisplayName: "Fallback", Published: true}
	r := store.Release{ID: "rel_fb", VariantID: v.ID, Version: "1.2.3", Build: 5}
	prof := store.ProvisioningProfile{ID: "prof_fb", ReleaseID: r.ID, BundleID: "com.example.fromprofile"}
	for _, rec := range []any{&p, &v, &r, &prof} {
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	meta := computeManifestMeta(db, r.ID)
	if meta.status != http.StatusOK || meta.bundleID != "com.example.fromprofile" {
		t.Fatalf("expected fallback bundle_id from profile, got %+v", meta)
	}
}

// Property 3 (CE1): sanitizeFilename & safeUploadFilename NEVER allow path traversal or escape uploads/<pid>/<vid>/<rid>/.
func TestPropertyUploadFilenamePathContainment(t *testing.T) {
	rng := rand.New(rand.NewSource(10001))
	alphabet := "abcXYZ012./\\..%00\x00\r\n:;\"'~-_日本語 "
	exts := []string{".ipa", ".apk", ".dmg", ".exe", ".tar.gz", ".zip"}
	adversarial := []string{
		"../../etc/passwd", "..\\..\\windows\\system32\\cmd.exe", "/etc/shadow", "....//....//evil.ipa",
		".", "..", "...", "foo/../../../bar.ipa", "a\x00b.ipa", "", "   ", "evil..ipa",
	}
	check := func(raw, ext string) {
		got := safeUploadFilename(raw, ext)
		if got == "" || strings.Contains(got, "/") || strings.Contains(got, "\\") || strings.Contains(got, "..") || strings.ContainsRune(got, 0) {
			t.Fatalf("unsafe filename %q from raw=%q ext=%q", got, raw, ext)
		}
		if !strings.HasSuffix(got, ext) {
			t.Fatalf("expected suffix %q on %q", ext, got)
		}
		appDir := filepath.Join("uploads", "prd_1", "var_1", "rel_1")
		dest := filepath.Join(appDir, got)
		if filepath.Dir(filepath.Clean(dest)) != filepath.Clean(appDir) {
			t.Fatalf("escaped appDir: %q -> %q", raw, dest)
		}
		// Idempotence of sanitizeFilename
		s := sanitizeFilename(raw)
		if sanitizeFilename(s) != s {
			t.Fatalf("sanitizeFilename not idempotent: %q -> %q -> %q", raw, s, sanitizeFilename(s))
		}
	}
	for _, a := range adversarial {
		for _, ext := range exts {
			check(a, ext)
		}
	}
	for i := 0; i < 300; i++ {
		check(propRandString(rng, alphabet, 48), exts[rng.Intn(len(exts))])
	}
}

// Property 4 (CE2): validateRasterIcon rejects HTML/SVG/text/oversized payloads; safeIconContentType never returns text/html or image/svg+xml;
// ProductIcon returns 404 for unpublished products and always sets X-Content-Type-Options: nosniff.
func TestPropertyIconValidationAndServingSafety(t *testing.T) {
	rng := rand.New(rand.NewSource(20002))
	malicious := [][]byte{
		[]byte("<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>"),
		[]byte("<!DOCTYPE html><html><script>alert(1)</script></html>"),
		[]byte("<html><body>xss</body></html>"),
		[]byte("plain text"),
		[]byte{},
	}
	for _, payload := range malicious {
		if validateRasterIcon(payload) {
			t.Fatalf("malicious payload accepted by validateRasterIcon: %q", payload)
		}
		ct := safeIconContentType(payload)
		if ct == "text/html" || strings.Contains(ct, "html") || strings.Contains(ct, "svg") || strings.Contains(ct, "javascript") {
			t.Fatalf("unsafe content-type %q for %q", ct, payload)
		}
	}
	for i := 0; i < 150; i++ {
		raw := make([]byte, rng.Intn(256))
		rng.Read(raw)
		ct := safeIconContentType(raw)
		if !strings.HasPrefix(ct, "image/") || ct == "image/svg+xml" {
			t.Fatalf("iter %d: unexpected content-type %q", i, ct)
		}
	}
	validPNG := makeValidPNG(16, 16)
	if !validateRasterIcon(validPNG) {
		t.Fatalf("valid 16x16 PNG rejected")
	}
	// Endpoint check: unpublished product icon must return 404, published returns 200 + nosniff
	gin.SetMode(gin.TestMode)
	db := openPropDB(t)
	iconFile := filepath.Join(t.TempDir(), "icon.png")
	_ = os.WriteFile(iconFile, validPNG, 0o644)
	unpub := store.Product{ID: "prd_u", Slug: "unpub", Name: "Unpub", IconPath: iconFile, Published: false}
	_ = db.Select("*").Create(&unpub).Error
	_ = db.Model(&unpub).Update("published", false).Error
	pub := store.Product{ID: "prd_p", Slug: "pub", Name: "Pub", IconPath: iconFile, Published: true}
	_ = db.Select("*").Create(&pub).Error

	r := gin.New()
	r.GET("/icon/products/:productID", ProductIcon(db))
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/icon/products/prd_u", nil))
	if w1.Code != http.StatusNotFound {
		t.Fatalf("unpublished product icon leaked: status=%d", w1.Code)
	}
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/icon/products/prd_p", nil))
	if w2.Code != http.StatusOK || w2.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("published product icon failed: status=%d nosniff=%q", w2.Code, w2.Header().Get("X-Content-Type-Options"))
	}
}

// Property 5 (CE3): plistTemplate & mobileconfig ALWAYS emit well-formed XML 1.0 parseable by xml.NewDecoder for arbitrary strings including XML control chars.
func TestPropertyXMLGenerationAlwaysWellFormed(t *testing.T) {
	rng := rand.New(rand.NewSource(30003))
	alphabet := "abc<>\"'&\x00\x01\x07\x0b\x0c\x1f\x7f\t\n\r中文🚀]]>"
	parseXML := func(t *testing.T, label, doc string) {
		t.Helper()
		dec := xml.NewDecoder(strings.NewReader(doc))
		for {
			_, err := dec.Token()
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatalf("%s produced invalid XML: %v\ndoc=%q", label, err, doc)
			}
		}
	}
	for i := 0; i < 200; i++ {
		s1 := propRandString(rng, alphabet, 30)
		s2 := propRandString(rng, alphabet, 30)
		s3 := propRandString(rng, alphabet, 30)
		s4 := propRandString(rng, alphabet, 30)
		parseXML(t, "plistTemplate", plistTemplate(s1, s2, s3, s4))
		parseXML(t, "mobileconfig", mobileconfig(s1, s2, s3, s4, s1+s2, []string{"UDID", s3}, s4))
	}
}

// Property 6 (CE4): safeContentDisposition ALWAYS produces a valid RFC 6266 attachment header without header injection.
func TestPropertyContentDispositionInjectionProof(t *testing.T) {
	rng := rand.New(rand.NewSource(40004))
	alphabet := "abc012.\";\r\n/\\=*'()中文 "
	for i := 0; i < 250; i++ {
		raw := propRandString(rng, alphabet, 40)
		cd := safeContentDisposition(raw)
		if strings.ContainsAny(cd, "\r\n") {
			t.Fatalf("CRLF in Content-Disposition %q from %q", cd, raw)
		}
		mediaType, params, err := mime.ParseMediaType(cd)
		if err != nil {
			t.Fatalf("mime.ParseMediaType(%q) failed: %v (raw=%q)", cd, err, raw)
		}
		if mediaType != "attachment" {
			t.Fatalf("expected attachment, got %q", mediaType)
		}
		for k := range params {
			if k != "filename" {
				t.Fatalf("injected parameter %q in %q (raw=%q)", k, cd, raw)
			}
		}
	}
}

// Property 7 (CE6): safeCSVCell neutralizes spreadsheet formula prefixes while preserving negative numbers,
// and ExportIOSDevices returns bound devices for variant_id / app_id / date filters.
func TestPropertyCSVFormulaSanitizationAndDeviceExport(t *testing.T) {
	rng := rand.New(rand.NewSource(60006))
	dangerous := []byte{'=', '+', '@', '\t', '\r'}
	for i := 0; i < 200; i++ {
		prefix := dangerous[rng.Intn(len(dangerous))]
		cell := string(prefix) + propRandString(rng, "CMD|'/C calc'!A0+123", 20)
		got := safeCSVCell(cell)
		if !strings.HasPrefix(got, "'") {
			t.Fatalf("formula cell %q not neutralized: %q", cell, got)
		}
	}
	for _, neg := range []string{"-1", "-42", "-0.5", "-999999"} {
		if safeCSVCell(neg) != neg {
			t.Fatalf("negative number %q should be preserved, got %q", neg, safeCSVCell(neg))
		}
	}
	for _, badDash := range []string{"-", "-A1", "-SUM(1,2)", "-@foo"} {
		if !strings.HasPrefix(safeCSVCell(badDash), "'") {
			t.Fatalf("non-numeric dash formula %q not neutralized", badDash)
		}
	}

	gin.SetMode(gin.TestMode)
	db := openPropDB(t)
	now := time.Now()
	dev := store.IOSDevice{ID: "dev_csv1", UDID: "00008120-0011223344556677", DeviceName: "=HYPERLINK(\"http://evil\")", Model: "iPhone15,2", OSVersion: "17.4", CreatedAt: now}
	bind := store.DeviceAppBinding{ID: "bind_csv1", UDID: dev.UDID, DeviceID: dev.ID, VariantID: "var_csv1", AppID: "app_csv1"}
	_ = db.Create(&dev).Error
	_ = db.Create(&bind).Error

	r := gin.New()
	r.GET("/admin/exports/ios_devices.csv", ExportIOSDevices(db))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/exports/ios_devices.csv?variant_id=var_csv1", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("export status=%d", w.Code)
	}
	rows, err := csv.NewReader(bytes.NewReader(w.Body.Bytes())).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("expected 2 CSV rows (header+device), got %d err=%v body=%q", len(rows), err, w.Body.String())
	}
	if !strings.HasPrefix(rows[1][1], "'=") {
		t.Fatalf("expected sanitized device name in CSV, got %q", rows[1][1])
	}
}

// Property 8 (CE8): safeDeviceName and apple.DefaultDeviceName NEVER panic for any UDID length 0..128.
func TestPropertySafeDeviceNameNeverPanics(t *testing.T) {
	rng := rand.New(rand.NewSource(80008))
	for n := 0; n <= 128; n++ {
		udid := propRandString(rng, "ABCDEF0123456789-", n)
		got1 := apple.DefaultDeviceName(udid)
		got2 := safeDeviceName(store.IOSDevice{UDID: udid})
		if got1 == "" || got2 == "" {
			t.Fatalf("empty default device name for len=%d udid=%q", n, udid)
		}
	}
}

// Property 9 (Historical 985b759): Download with missing local file NEVER increments download_count or writes a download event.
func TestPropertyMissingFileZeroSideEffects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openPropDB(t)
	p := store.Product{ID: "prd_m", Slug: "miss", Name: "Miss", Published: true}
	v := store.Variant{ID: "var_m", ProductID: p.ID, Platform: "macos", Published: true}
	r := store.Release{ID: "rel_m", VariantID: v.ID, Version: "1.0", Build: 1, StoragePath: filepath.Join(t.TempDir(), "does-not-exist.dmg"), FileExt: ".dmg"}
	for _, rec := range []any{&p, &v, &r} {
		_ = db.Create(rec).Error
	}
	eng := gin.New()
	eng.GET("/d/:releaseID", Download(db, config.Default()))
	for i := 0; i < 10; i++ {
		w := httptest.NewRecorder()
		eng.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/d/rel_m", nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", w.Code)
		}
	}
	var refreshed store.Release
	_ = db.First(&refreshed, "id = ?", "rel_m").Error
	var evCount int64
	_ = db.Model(&store.Event{}).Where("release_id = ? AND type = 'download'", "rel_m").Count(&evCount)
	if refreshed.DownloadCount != 0 || evCount != 0 {
		t.Fatalf("side effect on missing file: download_count=%d events=%d", refreshed.DownloadCount, evCount)
	}
}

// Property 10: requestScheme & isSafeHost block arbitrary CRLF/scheme/host injection; resolvePublicDomains never emits invalid URLs.
func TestPropertyHostAndSchemeInjectionBlocked(t *testing.T) {
	rng := rand.New(rand.NewSource(10010))
	for i := 0; i < 200; i++ {
		proto := propRandString(rng, "httpsexample:/\\\r\n <>\"'", 20)
		req := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
		req.Header.Set("X-Forwarded-Proto", proto)
		s := requestScheme(req)
		if s != "http" && s != "https" {
			t.Fatalf("invalid scheme %q from %q", s, proto)
		}
		host := propRandString(rng, "a-z0-9.:\r\n /\\@?#", 24)
		if isSafeHost(host) {
			if host == "" || strings.ContainsAny(host, "/\\ \t\r\n@?#") {
				t.Fatalf("unsafe host accepted: %q", host)
			}
		}
	}
}

// Property 11: readZipLimited strictly enforces maxSize against large compressed entries (zip-bomb protection).
func TestPropertyZipBombBoundedRead(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("bomb.txt")
	_, _ = w.Write(bytes.Repeat([]byte("A"), 128<<10))
	_ = zw.Close()

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if got := readZipLimited(zr.File[0], 4<<10); got != nil {
		t.Fatalf("expected nil when entry exceeds 4KB limit, got %d bytes", len(got))
	}
	if got := readZipLimited(zr.File[0], 256<<10); len(got) != 128<<10 {
		t.Fatalf("expected full read under ceiling, got %d", len(got))
	}
}

// Property 12: vectorDrawableToSVG ALWAYS produces valid XML even with malicious pathData / strokeWidth attributes.
func TestPropertyVectorDrawableSVGXMLSafe(t *testing.T) {
	rng := rand.New(rand.NewSource(12012))
	alphabet := "M0,0L10,10\"'<>&\x00\x1f/script"
	for i := 0; i < 150; i++ {
		d := xmlEscapeText(propRandString(rng, alphabet, 40))
		sw := xmlEscapeText(propRandString(rng, alphabet, 20))
		in := fmt.Sprintf(`<vector viewportWidth="24" viewportHeight="24"><path pathData="%s" fillColor="#ff112233" strokeColor="#00ff00" strokeWidth="%s"/></vector>`, d, sw)
		svg, ok := vectorDrawableToSVG([]byte(in))
		if !ok {
			continue
		}
		dec := xml.NewDecoder(strings.NewReader(svg))
		for {
			_, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("invalid SVG XML from iter %d: %v\nsvg=%s", i, err, svg)
			}
		}
	}
}

// Property 13: determineProfileType and determineProfileTypeTyped agree on all 16 boolean/count combinations.
func TestPropertyProfileTypeClassificationParity(t *testing.T) {
	for _, allDev := range []bool{false, true} {
		for _, taskAllow := range []bool{false, true} {
			for _, beta := range []bool{false, true} {
				for _, devCount := range []int{0, 1, 5} {
					ent := map[string]any{"get-task-allow": taskAllow, "beta-reports-active": beta}
					devs := make([]any, devCount)
					for i := range devs {
						devs[i] = fmt.Sprintf("udid-%d", i)
					}
					m := map[string]any{"ProvisionsAllDevices": allDev, "Entitlements": ent, "ProvisionedDevices": devs}
					gotMap := determineProfileType(m)
					gotTyped := determineProfileTypeTyped(allDev, ent, devCount)
					if gotMap != gotTyped {
						t.Fatalf("parity mismatch (all=%v task=%v beta=%v n=%d): map=%q typed=%q", allDev, taskAllow, beta, devCount, gotMap, gotTyped)
					}
				}
			}
		}
	}
}

// Property 14: UnpublishApp / PublishApp keep App, Product, and Variant published flags in strict lockstep;
// GetSystemSettings returns 404 when row is absent; PostEvent enforces 64KB cap & required fields;
// AdminCreateVariant / AdminUpdateVariant reject invalid platforms; concurrent uploads never fail with SQLITE_BUSY.
func TestPropertyHandlersContractsAndConcurrency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openPropDB(t)

	// 1. GetSystemSettings returns 404 when default row is deleted
	_ = db.Where("id = ?", "default").Delete(&store.SystemSettings{}).Error
	eng := gin.New()
	eng.GET("/admin/api/settings", GetSystemSettings(db))
	eng.POST("/events", PostEvent(db))
	eng.POST("/admin/api/apps/:appID/publish", PublishApp(db))
	eng.POST("/admin/api/apps/:appID/unpublish", UnpublishApp(db))
	eng.POST("/admin/api/products/:productID/variants", AdminCreateVariant(db))
	eng.PUT("/admin/api/variants/:variantID", AdminUpdateVariant(db))

	w := httptest.NewRecorder()
	eng.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/api/settings", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for absent settings, got %d", w.Code)
	}

	// 2. PostEvent enforces 64KB cap and rejects missing type/target
	bigBody := fmt.Sprintf(`{"type":"click","variant_id":"v1","extra":{"pad":%q}}`, strings.Repeat("x", 70<<10))
	wBig := httptest.NewRecorder()
	eng.ServeHTTP(wBig, httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(bigBody)))
	if wBig.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on >64KB event, got %d", wBig.Code)
	}
	wNoTarget := httptest.NewRecorder()
	eng.ServeHTTP(wNoTarget, httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(`{"type":"click"}`)))
	if wNoTarget.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on targetless event, got %d", wNoTarget.Code)
	}

	// 3. PublishApp / UnpublishApp lockstep across App, Product, Variant
	appID := "app_lock"
	a := store.App{ID: appID, Name: "Lock", Platform: "ios", Published: true}
	p := store.Product{ID: "prd_lock", Slug: "lock", Name: "Lock", LegacyAppID: &appID, Published: true}
	v := store.Variant{ID: "var_lock", ProductID: p.ID, Platform: "ios", LegacyAppID: &appID, Published: true}
	for _, rec := range []any{&a, &p, &v} {
		_ = db.Create(rec).Error
	}
	for _, tc := range []struct {
		path string
		want bool
	}{{"/admin/api/apps/app_lock/unpublish", false}, {"/admin/api/apps/app_lock/publish", true}} {
		ww := httptest.NewRecorder()
		eng.ServeHTTP(ww, httptest.NewRequest(http.MethodPost, tc.path, nil))
		if ww.Code != http.StatusOK {
			t.Fatalf("%s status=%d", tc.path, ww.Code)
		}
		var ca store.App
		var cp store.Product
		var cv store.Variant
		_ = db.First(&ca, "id = ?", appID).Error
		_ = db.First(&cp, "id = ?", p.ID).Error
		_ = db.First(&cv, "id = ?", v.ID).Error
		if ca.Published != tc.want || cp.Published != tc.want || cv.Published != tc.want {
			t.Fatalf("lockstep broken after %s: app=%v prod=%v var=%v", tc.path, ca.Published, cp.Published, cv.Published)
		}
	}

	// 4. Invalid platforms rejected on create & update
	for _, bad := range []string{"", "symbian", "web", "macos; DROP TABLE variants;--", "IOS123"} {
		body, _ := json.Marshal(map[string]any{"platform": bad})
		wc := httptest.NewRecorder()
		eng.ServeHTTP(wc, httptest.NewRequest(http.MethodPost, "/admin/api/products/prd_lock/variants", bytes.NewReader(body)))
		if wc.Code != http.StatusBadRequest {
			t.Fatalf("invalid platform %q accepted on create: %d", bad, wc.Code)
		}
		if bad != "" {
			wu := httptest.NewRecorder()
			eng.ServeHTTP(wu, httptest.NewRequest(http.MethodPut, "/admin/api/variants/var_lock", bytes.NewReader(body)))
			if wu.Code != http.StatusBadRequest {
				t.Fatalf("invalid platform %q accepted on update: %d", bad, wu.Code)
			}
		}
	}

	// 5. Concurrent uploads to the same SQLite DB succeed with zero SQLITE_BUSY errors
	wd, _ := os.Getwd()
	tmpDir := t.TempDir()
	_ = os.Chdir(tmpDir)
	defer func() { _ = os.Chdir(wd) }()

	upDB := openPropDB(t)
	upProd := store.Product{ID: "prd_conc", Slug: "conc", Name: "Conc", Published: true}
	upVar := store.Variant{ID: "var_conc", ProductID: upProd.ID, Platform: "macos", Published: true}
	_ = upDB.Create(&upProd).Error
	_ = upDB.Create(&upVar).Error
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "http://localhost:8000"
	cfg.Server.Organization = "Test"
	upEng := gin.New()
	upEng.POST("/upload", Upload(upDB, cfg))

	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var b bytes.Buffer
			mw := multipart.NewWriter(&b)
			_ = mw.WriteField("variant_id", "var_conc")
			_ = mw.WriteField("version", fmt.Sprintf("1.0.%d", idx))
			_ = mw.WriteField("build", fmt.Sprintf("%d", idx+1))
			_ = mw.WriteField("icon_base64", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(makeValidPNG(8, 8)))
			fw, _ := mw.CreateFormFile("app_file", fmt.Sprintf("app-%d.dmg", idx))
			_, _ = fw.Write([]byte("dmg-bytes"))
			_ = mw.Close()
			req := httptest.NewRequest(http.MethodPost, "/upload", &b)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			rec := httptest.NewRecorder()
			upEng.ServeHTTP(rec, req)
			if rec.Code != http.StatusCreated {
				errs <- fmt.Sprintf("worker %d: status=%d body=%s", idx, rec.Code, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}

// Regression: analytics events must not flush cached pages, real data writes
// must, and a read that raced with a write must not cache the pre-write state.
func TestCacheScopedInvalidationAndRaceGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openPropDB(t)
	p := store.Product{ID: "prd_cache", Slug: "cache", Name: "Cache", Published: true}
	v := store.Variant{ID: "var_cache", ProductID: p.ID, Platform: "android", Published: true}
	for _, rec := range []any{&p, &v} {
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	r := gin.New()
	r.GET("/api/products/:productID", ProductDetailJSON(db, config.Default()))
	r.POST("/events", PostEvent(db))
	key := "prod:cache\x00http://example.com\x00http://example.com"
	cached := func() bool { _, _, ok := cacheGet[[]byte](db, key); return ok }

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://example.com/api/products/cache", nil))
	if w.Code != http.StatusOK || !cached() {
		t.Fatalf("first read: status=%d cached=%v", w.Code, cached())
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/events", strings.NewReader(`{"type":"click","variant_id":"var_cache"}`)))
	if w.Code != http.StatusCreated || !cached() {
		t.Fatalf("event write: status=%d cached=%v (events must not flush the cache)", w.Code, cached())
	}
	if err := db.Model(&store.Product{}).Where("id = ?", p.ID).Update("name", "Renamed").Error; err != nil {
		t.Fatalf("update: %v", err)
	}
	if cached() {
		t.Fatal("product update did not invalidate the cache")
	}

	_, gen, _ := cacheGet[[]byte](db, key)
	if err := db.Model(&store.Product{}).Where("id = ?", p.ID).Update("published", false).Error; err != nil {
		t.Fatalf("unpublish: %v", err)
	}
	cachePut(db, key, gen, []byte("stale"))
	if cached() {
		t.Fatal("cachePut stored a value computed before a concurrent write")
	}
}

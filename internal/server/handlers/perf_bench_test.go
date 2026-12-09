package handlers

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

func openBenchDB(b *testing.B) *gorm.DB {
	b.Helper()
	path := filepath.Join(b.TempDir(), "bench.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		b.Fatalf("open bench db: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		b.Fatalf("auto migrate: %v", err)
	}
	return db
}

func makePNGBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func BenchmarkProductDetailJSON(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	db := openBenchDB(b)
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://dl.example.com"

	p := store.Product{ID: "prd_bench01", Slug: "bench-suite", Name: "Bench Suite", Published: true}
	_ = db.Create(&p).Error
	for i := 0; i < 4; i++ {
		plat := []string{"ios", "android", "macos", "windows"}[i]
		v := store.Variant{
			ID: fmt.Sprintf("var_bench%02d", i), ProductID: p.ID, Platform: plat,
			Identifier: fmt.Sprintf("com.bench.%s", plat), DisplayName: plat,
			InstallerType: "ipa", SortOrder: i, Published: true,
		}
		_ = db.Create(&v).Error
		for j := 0; j < 5; j++ {
			rel := store.Release{
				ID: fmt.Sprintf("rel_b%02d_%02d", i, j), VariantID: v.ID,
				Version: fmt.Sprintf("1.%d.0", j), Build: int64(j + 1),
				StoragePath: fmt.Sprintf("uploads/%s/%s/r%d/app.bin", p.ID, v.ID, j),
				CreatedAt:   time.Now().Add(time.Duration(j) * time.Minute),
			}
			_ = db.Create(&rel).Error
			if plat == "ios" {
				pp := store.ProvisioningProfile{
					ID: fmt.Sprintf("pp_%02d_%02d", i, j), ReleaseID: rel.ID,
					BundleID: "com.bench.ios", ProfileType: "ad-hoc",
					ProvisionedDevices: `["00008030-0011223344556677","00008030-1122334455667788"]`,
					Certificates:       `[{"name":"Apple Distribution","serial":"1234"}]`,
					Entitlements:       `{"application-identifier":"TEAM.com.bench.ios"}`,
				}
				_ = db.Create(&pp).Error
			}
		}
	}

	r := gin.New()
	r.GET("/api/products/:productID", ProductDetailJSON(db, cfg))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/products/bench-suite", nil)
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			b.Fatalf("status=%d", rr.Code)
		}
	}
}

func BenchmarkProductIcon(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	db := openBenchDB(b)
	dir := b.TempDir()
	iconPath := filepath.Join(dir, "icon.png")
	_ = os.WriteFile(iconPath, makePNGBytes(128, 128), 0o644)
	p := store.Product{ID: "prd_iconbench", Slug: "icon-bench", Name: "Icon Bench", IconPath: iconPath, Published: true}
	_ = db.Create(&p).Error

	r := gin.New()
	r.GET("/icon/products/:productID", ProductIcon(db))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/icon/products/prd_iconbench", nil)
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			b.Fatalf("status=%d", rr.Code)
		}
	}
}

func BenchmarkIOSManifest(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	db := openBenchDB(b)
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://dl.example.com"

	p := store.Product{ID: "prd_man01", Slug: "man-suite", Name: "Manifest Suite", Published: true}
	v := store.Variant{ID: "var_man01", ProductID: p.ID, Platform: "ios", Identifier: "com.bench.man", Published: true}
	rel := store.Release{ID: "rel_man01", VariantID: v.ID, Version: "2.3.4", Build: 42, StoragePath: "uploads/a/b/c/app.ipa"}
	_ = db.Create(&p).Error
	_ = db.Create(&v).Error
	_ = db.Create(&rel).Error

	r := gin.New()
	r.GET("/ios/:releaseID/manifest.plist", IOSManifest(db, cfg))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/ios/rel_man01/manifest.plist", nil)
		req.Header.Set("User-Agent", "appstored/1.0 iOS/18.0 Darwin/24.0.0")
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			b.Fatalf("status=%d", rr.Code)
		}
	}
}

func BenchmarkAdminListProducts100(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	db := openBenchDB(b)
	base := time.Now().Add(-200 * time.Hour)
	for i := 0; i < 100; i++ {
		p := store.Product{
			ID: fmt.Sprintf("prd_n1_%03d", i), Slug: fmt.Sprintf("prod-%03d", i),
			Name: fmt.Sprintf("Product %03d", i), Published: true,
			CreatedAt: base.Add(time.Duration(i) * time.Hour),
		}
		_ = db.Create(&p).Error
		for j := 0; j < 2; j++ {
			v := store.Variant{
				ID: fmt.Sprintf("var_n1_%03d_%d", i, j), ProductID: p.ID,
				Platform: []string{"ios", "android"}[j], Identifier: fmt.Sprintf("com.p%d.%d", i, j),
				Published: true, SortOrder: j,
			}
			_ = db.Create(&v).Error
			for k := 0; k < 3; k++ {
				rel := store.Release{
					ID: fmt.Sprintf("rel_n1_%03d_%d_%d", i, j, k), VariantID: v.ID,
					Version: fmt.Sprintf("1.%d.0", k), Build: int64(k + 1),
					DownloadCount: int64(k + 1), StoragePath: "uploads/x/app.bin",
					CreatedAt: base.Add(time.Duration(i*10+k) * time.Minute),
				}
				_ = db.Create(&rel).Error
			}
		}
	}

	r := gin.New()
	r.GET("/admin/api/products", AdminListProducts(db))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/api/products?limit=200", nil)
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			b.Fatalf("status=%d", rr.Code)
		}
	}
}

func BenchmarkAdminListEvents5000(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	db := openBenchDB(b)
	base := time.Now().Add(-5000 * time.Minute)
	events := make([]store.Event, 5000)
	for i := range events {
		events[i] = store.Event{
			VariantID: fmt.Sprintf("var_%02d", i%50),
			ReleaseID: fmt.Sprintf("rel_%03d", i%200),
			Type:      "download",
			Ts:        base.Add(time.Duration(i) * time.Minute),
		}
	}
	if err := db.CreateInBatches(events, 500).Error; err != nil {
		b.Fatalf("seed events: %v", err)
	}

	r := gin.New()
	r.GET("/admin/api/events", AdminListEvents(db))

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/admin/api/events?type=download&limit=20", nil)
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			b.Fatalf("status=%d", rr.Code)
		}
	}
}

func BenchmarkParseIPAFromPathLargeArchive(b *testing.B) {
	dir := b.TempDir()
	ipaPath := filepath.Join(dir, "big.ipa")
	f, err := os.Create(ipaPath)
	if err != nil {
		b.Fatalf("create ipa: %v", err)
	}
	zw := zip.NewWriter(f)
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.bench.big</string>
<key>CFBundleDisplayName</key><string>BigApp</string>
<key>CFBundleShortVersionString</key><string>3.2.1</string>
<key>CFBundleVersion</key><string>99</string>
<key>MinimumOSVersion</key><string>15.0</string>
<key>CFBundleIcons</key><dict><key>CFBundlePrimaryIcon</key><dict><key>CFBundleIconFiles</key><array><string>AppIcon60x60</string></array></dict></dict>
</dict></plist>`
	w, _ := zw.Create("Payload/BigApp.app/Info.plist")
	_, _ = w.Write([]byte(plist))
	iconW, _ := zw.Create("Payload/BigApp.app/AppIcon60x60@2x.png")
	_, _ = iconW.Write(makePNGBytes(120, 120))
	// Add 16MB of incompressible payload data + 300 dummy assets (typical real IPA)
	blob := make([]byte, 4*1024*1024)
	for i := range blob {
		blob[i] = byte((i*31 + 17) & 0xff)
	}
	for k := 0; k < 4; k++ {
		hdr := &zip.FileHeader{Name: fmt.Sprintf("Payload/BigApp.app/Frameworks/Lib%d.bin", k), Method: zip.Store}
		bw, _ := zw.CreateHeader(hdr)
		_, _ = bw.Write(blob)
	}
	for k := 0; k < 300; k++ {
		aw, _ := zw.Create(fmt.Sprintf("Payload/BigApp.app/assets/file_%03d.dat", k))
		_, _ = aw.Write([]byte("asset"))
	}
	_ = zw.Close()
	_ = f.Close()

	st, _ := os.Stat(ipaPath)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		info, err := parseIPAFromPath(ipaPath, "big.ipa", st.Size())
		if err != nil || info["bundle_id"] != "com.bench.big" {
			b.Fatalf("parseIPAFromPath: err=%v info=%+v", err, info)
		}
	}
}

func BenchmarkExtractAPKIconHeuristic(b *testing.B) {
	dir := b.TempDir()
	apkPath := filepath.Join(dir, "app.apk")
	f, err := os.Create(apkPath)
	if err != nil {
		b.Fatalf("create apk: %v", err)
	}
	zw := zip.NewWriter(f)
	// 80 PNGs under res/ mimicking Flutter/Android multi-density resources
	small := makePNGBytes(96, 96)
	large := makePNGBytes(192, 192)
	for i := 0; i < 80; i++ {
		w, _ := zw.Create(fmt.Sprintf("res/mipmap-xxhdpi-v4/img_%02d.png", i))
		if i == 79 {
			_, _ = w.Write(large)
		} else {
			_, _ = w.Write(small)
		}
	}
	_ = zw.Close()
	_ = f.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		icon := extractAPKIconHeuristic(apkPath)
		if icon == "" {
			b.Fatalf("expected icon")
		}
	}
}

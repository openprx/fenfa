package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// OpenDB opens SQLite with WAL, busy_timeout, prepared statements, and tuned PRAGMAs.
//
// Connection PRAGMAs go in the DSN so the driver applies them when it opens
// each connection. Running them through the prepared-statement cache breaks
// the database: go-sqlite3 leaves a statement that returned a row (busy_timeout,
// journal_mode) active, the cache never closes it, and the single connection
// then holds an open transaction, so no write ever commits.
func OpenDB(dsn string) (*gorm.DB, error) {
	lg := logger.New(log.New(os.Stderr, "\r\n", log.LstdFlags), logger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
	})
	params := "_busy_timeout=5000&_synchronous=NORMAL&_cache_size=-64000"
	if !strings.Contains(dsn, ":memory:") && !strings.Contains(dsn, "mode=memory") {
		params += "&_journal_mode=WAL"
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := gorm.Open(sqlite.Open(dsn+sep+params), &gorm.Config{
		PrepareStmt:            true,
		SkipDefaultTransaction: true,
		Logger:                 lg,
	})
	if err != nil {
		return nil, err
	}
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	// The driver has no DSN option for temp_store. Setting it returns no row,
	// so the cached statement completes and holds no transaction.
	if err := db.Exec("PRAGMA temp_store = MEMORY").Error; err != nil {
		return nil, err
	}
	return db, nil
}

func AutoMigrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&Product{}, &Variant{}, &App{}, &Release{}, &AuthToken{},
		&Event{}, &IOSDevice{}, &DeviceAppBinding{}, &SystemSettings{},
		&UDIDNonce{}, &ProvisioningProfile{}, &AccessToken{}, &AccessTokenProduct{},
		&SigningPolicy{}, &SigningSecret{}, &ProductWebhook{}, &ShareLink{}, &ServerKey{},
	); err != nil {
		return err
	}
	if err := migrateLegacyApps(db); err != nil {
		return err
	}
	if db.Migrator().HasColumn(&SystemSettings{}, "bundle_id_prefix") {
		_ = db.Migrator().DropColumn(&SystemSettings{}, "bundle_id_prefix")
	}
	var settings SystemSettings
	if err := db.Where("id = ?", "default").First(&settings).Error; err == gorm.ErrRecordNotFound {
		return db.Create(&SystemSettings{
			ID: "default", PrimaryDomain: "http://localhost:8000",
			SecondaryDomains: "[]", Organization: "Fenfa Distribution", UpdatedAt: time.Now(),
		}).Error
	}
	return nil
}

func migrateLegacyApps(db *gorm.DB) error {
	var apps []App
	if err := db.Find(&apps).Error; err != nil || len(apps) == 0 {
		return err
	}
	for _, app := range apps {
		product, err := ensureLegacyProduct(db, app)
		if err != nil {
			return err
		}
		variant, err := ensureLegacyVariant(db, product, app)
		if err != nil {
			return err
		}
		for _, m := range []any{&Release{}, &DeviceAppBinding{}, &UDIDNonce{}} {
			if err := db.Model(m).Where("app_id = ? AND (variant_id = '' OR variant_id IS NULL)", app.ID).
				Update("variant_id", variant.ID).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureLegacyProduct(db *gorm.DB, app App) (Product, error) {
	var product Product
	err := db.Where("legacy_app_id = ?", app.ID).First(&product).Error
	if err == nil {
		if product.Slug == "" {
			product.Slug = nextProductSlug(db, app.Name, app.ID)
			if err := db.Model(&product).Update("slug", product.Slug).Error; err != nil {
				return Product{}, err
			}
		}
		return product, nil
	}
	if err != gorm.ErrRecordNotFound {
		return Product{}, err
	}
	legacyID := app.ID
	product = Product{
		ID: "prd_" + randHexN(8), Slug: nextProductSlug(db, app.Name, app.ID),
		Name:     firstNonEmpty(app.Name, app.BundleID, app.ApplicationID, app.ID),
		IconPath: app.IconPath, Published: app.Published, LegacyAppID: &legacyID,
	}
	if err := db.Select("*").Create(&product).Error; err != nil {
		return Product{}, err
	}
	if !app.Published {
		product.Published = false
		return product, db.Model(&product).Update("published", false).Error
	}
	return product, nil
}

func ensureLegacyVariant(db *gorm.DB, product Product, app App) (Variant, error) {
	var variant Variant
	err := db.Where("legacy_app_id = ?", app.ID).First(&variant).Error
	if err == nil {
		return variant, nil
	}
	if err != gorm.ErrRecordNotFound {
		return Variant{}, err
	}
	legacyID := app.ID
	ident := firstNonEmpty(app.BundleID, app.ApplicationID, app.ID)
	variant = Variant{
		ID: "var_" + randHexN(8), ProductID: product.ID, Platform: app.Platform,
		Identifier: ident, DisplayName: firstNonEmpty(app.Name, product.Name, ident),
		InstallerType: installerTypeForPlatform(app.Platform), Published: app.Published, LegacyAppID: &legacyID,
	}
	if err := db.Select("*").Create(&variant).Error; err != nil {
		return Variant{}, err
	}
	if !app.Published {
		variant.Published = false
		return variant, db.Model(&variant).Update("published", false).Error
	}
	return variant, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func installerTypeForPlatform(platform string) string {
	return map[string]string{"ios": "ipa", "android": "apk", "macos": "dmg", "windows": "exe", "linux": "appimage"}[strings.ToLower(platform)]
}

func nextProductSlug(db *gorm.DB, name, fallback string) string {
	base := firstNonEmpty(slugify(name), slugify(fallback), "product")
	var existing []string
	db.Model(&Product{}).Where("slug = ? OR slug LIKE ?", base, base+"-%").Pluck("slug", &existing)
	used := make(map[string]struct{}, len(existing))
	for _, s := range existing {
		used[s] = struct{}{}
	}
	if _, ok := used[base]; !ok {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if _, ok := used[cand]; !ok {
			return cand
		}
	}
}

func slugify(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func randHexN(n int) string {
	if n <= 0 {
		return ""
	}
	buf := make([]byte, (n+1)/2)
	if _, err := rand.Read(buf); err != nil {
		return strings.Repeat("0", n)
	}
	return hex.EncodeToString(buf)[:n]
}

package store

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Property (CE5 & Historical 985b759): AutoMigrate is idempotent, preserves Published=false on legacy apps and
// products/variants across restarts, and never overwrites admin edits on migrated rows.
func TestPropertyAutoMigrateIdempotenceAndUnpublishedPreservation(t *testing.T) {
	rng := rand.New(rand.NewSource(50005))
	dbPath := filepath.Join(t.TempDir(), "migrate.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("initial migrate: %v", err)
	}

	const N = 30
	wantPub := make(map[string]bool, N)
	for i := 0; i < N; i++ {
		id := fmt.Sprintf("app_%02d", i)
		pub := rng.Intn(2) == 1
		wantPub[id] = pub
		app := App{ID: id, Name: fmt.Sprintf("App %d", i), Platform: "ios", BundleID: fmt.Sprintf("com.test.a%d", i), Published: pub}
		if err := db.Select("*").Create(&app).Error; err != nil {
			t.Fatalf("create app %s: %v", id, err)
		}
		if !pub {
			_ = db.Model(&app).Update("published", false).Error
		}
	}

	// First backfill creates products + variants matching app.Published
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	for id, pub := range wantPub {
		var p Product
		var v Variant
		if err := db.Where("legacy_app_id = ?", id).First(&p).Error; err != nil {
			t.Fatalf("missing product for %s: %v", id, err)
		}
		if err := db.Where("legacy_app_id = ?", id).First(&v).Error; err != nil {
			t.Fatalf("missing variant for %s: %v", id, err)
		}
		if p.Published != pub || v.Published != pub {
			t.Fatalf("CE5 regression on %s: want published=%v, got prod=%v var=%v", id, pub, p.Published, v.Published)
		}
	}

	// Simulate admin edits on migrated products/variants, then re-run AutoMigrate 3 times
	_ = db.Model(&Product{}).Where("legacy_app_id = ?", "app_00").Updates(map[string]any{"name": "Renamed By Admin", "published": false}).Error
	_ = db.Model(&Variant{}).Where("legacy_app_id = ?", "app_00").Update("published", false).Error
	for round := 0; round < 3; round++ {
		if err := AutoMigrate(db); err != nil {
			t.Fatalf("migrate round %d: %v", round, err)
		}
	}
	var p0 Product
	var v0 Variant
	_ = db.Where("legacy_app_id = ?", "app_00").First(&p0).Error
	_ = db.Where("legacy_app_id = ?", "app_00").First(&v0).Error
	if p0.Name != "Renamed By Admin" || p0.Published || v0.Published {
		t.Fatalf("CE5 regression: AutoMigrate overwrote admin edits: prod=%+v var=%+v", p0, v0)
	}
	var prodCount, varCount int64
	_ = db.Model(&Product{}).Count(&prodCount)
	_ = db.Model(&Variant{}).Count(&varCount)
	if prodCount != N || varCount != N {
		t.Fatalf("AutoMigrate not idempotent: products=%d variants=%d want %d", prodCount, varCount, N)
	}
}

// Regression: OpenDB must commit migrations and transactional writes. Running
// row-returning PRAGMAs through the prepared-statement cache left the single
// connection inside an open transaction, so every commit failed with
// "SQL statements in progress" and a fresh database stayed empty.
func TestOpenDBCommitsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fenfa.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	if err := AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.Create(&Product{ID: "prd_regress", Slug: "regress", Name: "Regress"}).Error
	}); err != nil {
		t.Fatalf("transactional write: %v", err)
	}
	var timeout int
	if err := db.Raw("PRAGMA busy_timeout").Scan(&timeout).Error; err != nil || timeout != 5000 {
		t.Fatalf("busy_timeout = %d, err=%v", timeout, err)
	}

	other, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("open second connection: %v", err)
	}
	otherDB, _ := other.DB()
	t.Cleanup(func() { otherDB.Close() })
	var n int64
	if err := other.Model(&Product{}).Where("id = ?", "prd_regress").Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("committed row not visible to another connection: n=%d err=%v", n, err)
	}
	var mode string
	if err := other.Raw("PRAGMA journal_mode").Scan(&mode).Error; err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, err=%v", mode, err)
	}
}

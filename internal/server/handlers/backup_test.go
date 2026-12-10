package handlers

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/store"
)

func TestSnapshotDatabaseWritesGzippedCopy(t *testing.T) {
	db := openAdminProductsTestDB(t)
	if err := db.Create(&store.Product{ID: "prd_snap", Slug: "snap", Name: "Snap"}).Error; err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "fenfa.db.gz")
	if err := snapshotDatabase(db, filepath.Join(dir, "fenfa.db"), archive); err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("archive is not gzip: %v", err)
	}
	restored := filepath.Join(dir, "restored.db")
	out, err := os.Create(restored)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, zr); err != nil {
		t.Fatal(err)
	}
	out.Close()

	copyDB, err := gorm.Open(sqlite.Open(restored), &gorm.Config{})
	if err != nil {
		t.Fatalf("open restored copy: %v", err)
	}
	var p store.Product
	if err := copyDB.Where("id = ?", "prd_snap").First(&p).Error; err != nil || p.Name != "Snap" {
		t.Fatalf("restored copy lacks the product: %+v %v", p, err)
	}
}

func TestBackupKeysToDeleteKeepsNewest(t *testing.T) {
	keys := []string{
		"backups/fenfa-20261203T000000Z.db.gz",
		"backups/fenfa-20261201T000000Z.db.gz",
		"backups/fenfa-notes.txt",
		"backups/fenfa-20261202T000000Z.db.gz",
		"uploads/fenfa-20261101T000000Z.db.gz",
	}
	got := backupKeysToDelete(keys, 2)
	if want := []string{"backups/fenfa-20261201T000000Z.db.gz"}; !slices.Equal(got, want) {
		t.Fatalf("delete = %v, want %v", got, want)
	}
	if got := backupKeysToDelete(keys, 3); got != nil {
		t.Fatalf("keep 3 of 3 deleted %v", got)
	}
}

package handlers

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openprx/fenfa/internal/store"
)

func TestPruneVariantReleasesKeepsNewestAndTheUpload(t *testing.T) {
	db := openAdminProductsTestDB(t)
	dir := t.TempDir()
	base := time.Now().Add(-time.Hour)
	// Builds 1..4 plus a just-uploaded build 2 that ranks below build 4 and 3.
	rels := []store.Release{
		{ID: "rel_b1", Build: 1}, {ID: "rel_b2", Build: 2}, {ID: "rel_b3", Build: 3}, {ID: "rel_b4", Build: 4},
		{ID: "rel_new", Build: 2},
	}
	for i := range rels {
		rels[i].VariantID = "var_keep"
		rels[i].CreatedAt = base.Add(time.Duration(i) * time.Minute)
		rels[i].StoragePath = filepath.Join(dir, rels[i].ID+".tar.gz")
		if err := os.WriteFile(rels[i].StoragePath, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&rels[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	other := store.Release{ID: "rel_other", VariantID: "var_other", Build: 1, CreatedAt: base}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	if err := pruneVariantReleases(db, "var_keep", "rel_new", 2); err != nil {
		t.Fatalf("prune: %v", err)
	}
	var left []string
	db.Model(&store.Release{}).Order("id").Pluck("id", &left)
	if want := []string{"rel_b4", "rel_new", "rel_other"}; !slices.Equal(left, want) {
		t.Fatalf("releases left = %v, want %v", left, want)
	}
	for _, r := range rels {
		_, err := os.Stat(r.StoragePath)
		kept := r.ID == "rel_b4" || r.ID == "rel_new"
		if kept != (err == nil) {
			t.Errorf("%s file exists=%v, want %v", r.ID, err == nil, kept)
		}
	}

	if err := pruneVariantReleases(db, "var_keep", "rel_new", 0); err != nil {
		t.Fatalf("keep all: %v", err)
	}
	var n int64
	db.Model(&store.Release{}).Where("variant_id = ?", "var_keep").Count(&n)
	if n != 2 {
		t.Fatalf("retain 0 deleted releases: %d left", n)
	}
}

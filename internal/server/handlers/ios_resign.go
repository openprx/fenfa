package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

// iosResignMu runs one background re-signing at a time.
var iosResignMu sync.Mutex

// releasesMissingDevices returns the newest release of every iOS variant with
// a server signing policy whose profile lacks any of udids.
func releasesMissingDevices(db *gorm.DB, udids []string) ([]store.Release, error) {
	var variantIDs []string
	if err := db.Model(&store.SigningPolicy{}).Joins("JOIN variants ON variants.id = signing_policies.variant_id").
		Where("variants.platform = ?", "ios").Pluck("signing_policies.variant_id", &variantIDs).Error; err != nil {
		return nil, err
	}
	var out []store.Release
	for _, vid := range variantIDs {
		var rel store.Release
		if err := db.Where("variant_id = ?", vid).Order("created_at DESC").Limit(1).Find(&rel).Error; err != nil {
			return nil, err
		}
		if rel.ID == "" {
			continue
		}
		var p store.ProvisioningProfile
		if err := db.Where("release_id = ?", rel.ID).Limit(1).Find(&p).Error; err != nil {
			return nil, err
		}
		if !p.ProvisionsAllDevices && !listsUDIDs(p.ProvisionedDevices, udids) {
			out = append(out, rel)
		}
	}
	return out, nil
}

func listsUDIDs(provisioned string, udids []string) bool {
	var listed []string
	_ = json.Unmarshal([]byte(provisioned), &listed)
	set := make(map[string]bool, len(listed))
	for _, u := range listed {
		set[strings.ToLower(u)] = true
	}
	for _, u := range udids {
		if !set[strings.ToLower(u)] {
			return false
		}
	}
	return true
}

// resignForNewDevices re-signs, in the background, the releases
// releasesMissingDevices finds for devices just registered with Apple, so
// their testers can install without a new upload. It returns how many
// releases it queued; each result is recorded as a resign or resign_failed event.
func resignForNewDevices(db *gorm.DB, cfg *config.Config, udids []string) int {
	if len(udids) == 0 {
		return 0
	}
	rels, err := releasesMissingDevices(db, udids)
	if err != nil {
		log.Printf("[resign] find releases: %v", err)
		return 0
	}
	if len(rels) == 0 {
		return 0
	}
	go func() {
		iosResignMu.Lock()
		defer iosResignMu.Unlock()
		// Look again: a re-signing that waited for the lock may already cover these devices.
		rels, err := releasesMissingDevices(db, udids)
		if err != nil {
			log.Printf("[resign] find releases: %v", err)
			return
		}
		for _, rel := range rels {
			ev := store.Event{Type: "resign", VariantID: rel.VariantID, ReleaseID: rel.ID}
			if err := resignIOSRelease(context.Background(), db, cfg, rel); err != nil {
				log.Printf("[resign] release %s: %v", rel.ID, err)
				ev.Type, ev.Extra = "resign_failed", err.Error()
			}
			_ = db.Create(&ev).Error
		}
	}()
	return len(rels)
}

// resignIOSRelease signs a copy of the stored IPA with the variant's policy,
// then swaps it in and updates the release's hash, size, and profile together.
func resignIOSRelease(ctx context.Context, db *gorm.DB, cfg *config.Config, rel store.Release) error {
	if strings.HasPrefix(rel.StoragePath, "s3://") {
		return errors.New("re-signing builds stored in S3 is not supported; upload a new build")
	}
	src := filepath.FromSlash(rel.StoragePath)
	tmp := filepath.Join(filepath.Dir(src), ".resign-"+filepath.Base(src))
	if err := copyFile(src, tmp); err != nil {
		return errors.New("could not copy the stored IPA")
	}
	defer os.Remove(tmp)
	settings, _ := getCachedSettings(db)
	if _, _, err := prepareSignedRelease(ctx, db, cfg, rel.VariantID, "ios", tmp, settings); err != nil {
		return err
	}
	sha, size, err := hashReleaseFile(tmp)
	if err != nil {
		return err
	}
	if sha == rel.SHA256 {
		return errors.New("the build is not an Ad Hoc build Fenfa can re-sign; upload a new build")
	}
	profile := readProvisioningProfile(rel.ID, tmp)
	if dc := cacheFor(db); dc != nil {
		dc.writeMu.Lock()
		defer dc.writeMu.Unlock()
	}
	return db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&store.Release{}).Where("id = ? AND sha256 = ?", rel.ID, rel.SHA256).Updates(map[string]any{"sha256": sha, "size_bytes": size})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("the release was changed or deleted while it was re-signed")
		}
		if err := tx.Where("release_id = ?", rel.ID).Delete(&store.ProvisioningProfile{}).Error; err != nil {
			return err
		}
		if profile != nil {
			if err := tx.Create(profile).Error; err != nil {
				return err
			}
		}
		// Inside the transaction, so a failed swap leaves the record as it was.
		return os.Rename(tmp, src)
	})
}

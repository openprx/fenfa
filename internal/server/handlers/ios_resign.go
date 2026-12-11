package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	s3client "github.com/openprx/fenfa/internal/s3"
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
	settings, _ := getCachedSettings(db)
	src := filepath.FromSlash(rel.StoragePath)
	tmp := filepath.Join(filepath.Dir(src), ".resign-"+filepath.Base(src))
	var cloud *s3client.Client
	oldKey, storedInS3 := strings.CutPrefix(rel.StoragePath, "s3://")
	if storedInS3 {
		if !cfg.Server.PrivateS3 {
			return errors.New("re-signing builds stored in S3 requires private S3 distribution; upload a new build")
		}
		var err error
		cloud, err = privateS3Client(settings)
		if err != nil {
			return err
		}
		s3Ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		ctx = s3Ctx
		dir, err := os.MkdirTemp("", "fenfa-resign-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		tmp = filepath.Join(dir, "release.ipa")
		if err := stageS3IPA(ctx, cloud, oldKey, tmp); err != nil {
			return err
		}
	} else if err := copyFile(src, tmp); err != nil {
		return errors.New("could not copy the stored IPA")
	}
	defer os.Remove(tmp)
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
	updates := map[string]any{"sha256": sha, "size_bytes": size}
	var newKey string
	if cloud != nil {
		newKey = path.Join("uploads", "resigned", rel.ID, randHexN(16)+".ipa")
		file, err := os.Open(tmp)
		if err != nil {
			return err
		}
		err = cloud.Upload(ctx, newKey, file, contentTypeForExt(".ipa"))
		file.Close()
		if err != nil {
			return err
		}
		updates["storage_path"] = "s3://" + newKey
	}
	err = saveResignedRelease(db, rel, updates, profile, func() error {
		if cloud != nil {
			return nil
		}
		return os.Rename(tmp, src)
	})
	if cloud != nil {
		removeKey := oldKey
		if err != nil {
			removeKey = newKey
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if cleanupErr := cloud.Delete(cleanup, removeKey); cleanupErr != nil {
			log.Printf("[resign] release %s: delete superseded S3 object: %v", rel.ID, cleanupErr)
		}
	}
	return err
}

func stageS3IPA(ctx context.Context, cloud *s3client.Client, key, filename string) error {
	body, err := cloud.Download(ctx, key)
	if err != nil {
		return err
	}
	defer body.Close()
	file, err := os.Create(filename)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, body)
	return errors.Join(err, file.Close())
}

func saveResignedRelease(db *gorm.DB, rel store.Release, updates map[string]any, profile *store.ProvisioningProfile, swap func() error) error {
	if dc := cacheFor(db); dc != nil {
		dc.writeMu.Lock()
		defer dc.writeMu.Unlock()
	}
	return db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&store.Release{}).Where("id = ? AND sha256 = ? AND storage_path = ?", rel.ID, rel.SHA256, rel.StoragePath).Updates(updates)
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
		return swap()
	})
}

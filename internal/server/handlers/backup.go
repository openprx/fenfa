package handlers

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	s3client "github.com/openprx/fenfa/internal/s3"
	"github.com/openprx/fenfa/internal/store"
)

const (
	backupKeyPrefix     = "backups/fenfa-"
	backupKeySuffix     = ".db.gz"
	backupPollInterval  = 5 * time.Minute
	backupRetryInterval = time.Hour
	defaultBackupHours  = 24
	defaultBackupKeep   = 7
)

var (
	backupMu         sync.Mutex
	errBackupRunning = errors.New("a backup is already running")
	errBackupNoS3    = errors.New("backups need S3/R2 credentials in system settings")
)

type backupResult struct {
	Key       string    `json:"key"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
	Deleted   int       `json:"deleted"`
}

// backupSchedule returns the interval and copies to keep, using the defaults
// when the settings row predates these columns or was saved without them.
func backupSchedule(s store.SystemSettings) (time.Duration, int) {
	hours, keep := s.BackupIntervalHours, s.BackupKeep
	if hours <= 0 {
		hours = defaultBackupHours
	}
	if keep <= 0 {
		keep = defaultBackupKeep
	}
	return time.Duration(hours) * time.Hour, keep
}

// RunBackupScheduler starts a backup whenever one is due. A failed attempt is
// retried after backupRetryInterval rather than on every poll.
func RunBackupScheduler(db *gorm.DB) {
	var lastAttempt time.Time
	for range time.Tick(backupPollInterval) {
		var s store.SystemSettings
		if err := db.Where("id = ?", "default").First(&s).Error; err != nil {
			log.Printf("[backup] load settings: %v", err)
			continue
		}
		interval, _ := backupSchedule(s)
		if !s.BackupEnabled || time.Since(lastAttempt) < backupRetryInterval || (s.LastBackupAt != nil && time.Since(*s.LastBackupAt) < interval) {
			continue
		}
		lastAttempt = time.Now()
		if _, err := runBackup(context.Background(), db); err != nil && !errors.Is(err, errBackupRunning) {
			log.Printf("[backup] %v", err)
		}
	}
}

// runBackup uploads a gzipped snapshot of the database to S3, deletes copies
// beyond the configured count, and records the outcome in system settings.
func runBackup(ctx context.Context, db *gorm.DB) (backupResult, error) {
	if !backupMu.TryLock() {
		return backupResult{}, errBackupRunning
	}
	defer backupMu.Unlock()
	var s store.SystemSettings
	if err := db.Where("id = ?", "default").First(&s).Error; err != nil {
		return backupResult{}, err
	}
	res, err := uploadBackup(ctx, db, s)
	status := map[string]any{"last_backup_error": ""}
	if err != nil {
		status["last_backup_error"] = err.Error()
	}
	if res.Key != "" { // uploaded, even if deleting old copies failed
		status["last_backup_at"], status["last_backup_key"] = res.CreatedAt, res.Key
	}
	if dbErr := db.Model(&store.SystemSettings{}).Where("id = ?", "default").Updates(status).Error; dbErr != nil && err == nil {
		err = dbErr
	}
	return res, err
}

func uploadBackup(ctx context.Context, db *gorm.DB, s store.SystemSettings) (backupResult, error) {
	if s.S3Endpoint == "" || s.S3Bucket == "" || s.S3AccessKey == "" || s.S3SecretKey == "" {
		return backupResult{}, errBackupNoS3
	}
	dir, err := os.MkdirTemp("", "fenfa-backup-")
	if err != nil {
		return backupResult{}, err
	}
	defer os.RemoveAll(dir)
	archive := filepath.Join(dir, "fenfa.db.gz")
	if err := snapshotDatabase(db, filepath.Join(dir, "fenfa.db"), archive); err != nil {
		return backupResult{}, err
	}
	f, err := os.Open(archive)
	if err != nil {
		return backupResult{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return backupResult{}, err
	}
	now := time.Now().UTC()
	res := backupResult{Key: backupKeyPrefix + now.Format("20060102T150405Z") + backupKeySuffix, SizeBytes: info.Size(), CreatedAt: now}
	client := s3client.NewClient(s.S3Endpoint, s.S3Bucket, s.S3AccessKey, s.S3SecretKey)
	if err := client.Upload(ctx, res.Key, f, "application/gzip"); err != nil {
		return backupResult{}, err
	}
	keys, err := client.List(ctx, backupKeyPrefix)
	if err != nil {
		return res, err
	}
	_, keep := backupSchedule(s)
	for _, k := range backupKeysToDelete(keys, keep) {
		if err := client.Delete(ctx, k); err != nil {
			return res, errors.New("backup uploaded but deleting old copy " + k + " failed: " + err.Error())
		}
		res.Deleted++
	}
	return res, nil
}

// snapshotDatabase writes a consistent copy of the live database to dbPath
// with VACUUM INTO and gzips it to archive.
func snapshotDatabase(db *gorm.DB, dbPath, archive string) error {
	if err := db.Exec("VACUUM INTO ?", dbPath).Error; err != nil {
		return errors.New("database snapshot failed: " + err.Error())
	}
	src, err := os.Open(dbPath)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.Create(archive)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(dst)
	if _, err := io.Copy(zw, src); err != nil {
		dst.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

// backupKeysToDelete returns the backup keys beyond the newest keep. Keys
// embed a UTC timestamp, so they sort by age; other objects are ignored.
func backupKeysToDelete(keys []string, keep int) []string {
	var backups []string
	for _, k := range keys {
		if strings.HasPrefix(k, backupKeyPrefix) && strings.HasSuffix(k, backupKeySuffix) {
			backups = append(backups, k)
		}
	}
	if len(backups) <= keep {
		return nil
	}
	sort.Strings(backups)
	return backups[:len(backups)-keep]
}

// AdminRunBackup runs one backup now.
func AdminRunBackup(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		res, err := runBackup(c.Request.Context(), db)
		switch {
		case errors.Is(err, errBackupRunning):
			errJSON(c, http.StatusConflict, "BACKUP_RUNNING", err.Error())
		case errors.Is(err, errBackupNoS3):
			errJSON(c, http.StatusBadRequest, "S3_NOT_CONFIGURED", err.Error())
		case err != nil:
			errJSON(c, http.StatusBadGateway, "BACKUP_FAILED", err.Error())
		default:
			okJSON(c, http.StatusOK, res)
		}
	}
}

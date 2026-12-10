package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/store"
)

func trimDomainURL(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

type SystemSettingsResponse struct {
	PrimaryDomain       string     `json:"primary_domain"`
	SecondaryDomains    []string   `json:"secondary_domains"`
	Organization        string     `json:"organization"`
	UpdatedAt           string     `json:"updated_at"`
	StorageType         string     `json:"storage_type"`
	UploadDomain        string     `json:"upload_domain,omitempty"`
	S3Configured        bool       `json:"s3_configured"`
	S3AccessKeySet      bool       `json:"s3_access_key_set"`
	S3Endpoint          string     `json:"s3_endpoint,omitempty"`
	S3Bucket            string     `json:"s3_bucket,omitempty"`
	S3PublicURL         string     `json:"s3_public_url,omitempty"`
	AppleConfigured     bool       `json:"apple_configured"`
	ApplePrivateKeySet  bool       `json:"apple_private_key_set"`
	AppleKeyID          string     `json:"apple_key_id,omitempty"`
	AppleIssuerID       string     `json:"apple_issuer_id,omitempty"`
	AppleTeamID         string     `json:"apple_team_id,omitempty"`
	BackupEnabled       bool       `json:"backup_enabled"`
	BackupIntervalHours int        `json:"backup_interval_hours"`
	BackupKeep          int        `json:"backup_keep"`
	LastBackupAt        *time.Time `json:"last_backup_at,omitempty"`
	LastBackupKey       string     `json:"last_backup_key,omitempty"`
	LastBackupError     string     `json:"last_backup_error,omitempty"`
}

type SystemSettingsUpdateRequest struct {
	PrimaryDomain       string   `json:"primary_domain"`
	SecondaryDomains    []string `json:"secondary_domains"`
	Organization        string   `json:"organization"`
	StorageType         *string  `json:"storage_type,omitempty"`
	UploadDomain        *string  `json:"upload_domain,omitempty"`
	S3Endpoint          *string  `json:"s3_endpoint,omitempty"`
	S3Bucket            *string  `json:"s3_bucket,omitempty"`
	S3AccessKey         *string  `json:"s3_access_key,omitempty"`
	S3SecretKey         *string  `json:"s3_secret_key,omitempty"`
	S3PublicURL         *string  `json:"s3_public_url,omitempty"`
	AppleKeyID          string   `json:"apple_key_id,omitempty"`
	AppleIssuerID       string   `json:"apple_issuer_id,omitempty"`
	ApplePrivateKey     string   `json:"apple_private_key,omitempty"`
	AppleTeamID         string   `json:"apple_team_id,omitempty"`
	BackupEnabled       *bool    `json:"backup_enabled,omitempty"`
	BackupIntervalHours *int     `json:"backup_interval_hours,omitempty"`
	BackupKeep          *int     `json:"backup_keep,omitempty"`
}

func buildSettingsResponse(s store.SystemSettings) SystemSettingsResponse {
	sec := []string{}
	if s.SecondaryDomains != "" {
		_ = json.Unmarshal([]byte(s.SecondaryDomains), &sec)
	}
	if sec == nil {
		sec = []string{}
	}
	interval, keep := backupSchedule(s)
	return SystemSettingsResponse{
		BackupEnabled: s.BackupEnabled, BackupIntervalHours: int(interval / time.Hour), BackupKeep: keep,
		LastBackupAt: s.LastBackupAt, LastBackupKey: s.LastBackupKey, LastBackupError: s.LastBackupError,
		PrimaryDomain: s.PrimaryDomain, SecondaryDomains: sec, Organization: s.Organization,
		UpdatedAt: s.UpdatedAt.Format(time.RFC3339), StorageType: coalesceFirstNonEmpty(s.StorageType, "local"),
		UploadDomain: s.UploadDomain, S3Configured: s.S3Endpoint != "" && s.S3Bucket != "" && s.S3AccessKey != "" && s.S3SecretKey != "",
		S3AccessKeySet: s.S3AccessKey != "", S3Endpoint: s.S3Endpoint, S3Bucket: s.S3Bucket, S3PublicURL: s.S3PublicURL,
		AppleConfigured: s.AppleKeyID != "" && s.AppleIssuerID != "" && s.ApplePrivateKey != "", ApplePrivateKeySet: s.ApplePrivateKey != "",
		AppleKeyID: s.AppleKeyID, AppleIssuerID: s.AppleIssuerID, AppleTeamID: s.AppleTeamID,
	}
}

func GetSystemSettings(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		s, ok := getCachedSettings(db)
		if !ok {
			errJSON(c, http.StatusNotFound, "SETTINGS_NOT_FOUND", "System settings not found")
			return
		}
		okJSON(c, http.StatusOK, buildSettingsResponse(s))
	}
}

func UpdateSystemSettings(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req SystemSettingsUpdateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body")
			return
		}
		req.PrimaryDomain = trimDomainURL(req.PrimaryDomain)
		for i, d := range req.SecondaryDomains {
			req.SecondaryDomains[i] = trimDomainURL(d)
		}
		if req.PrimaryDomain == "" || req.Organization == "" {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "Primary domain and organization are required")
			return
		}
		secJSON := "[]"
		if len(req.SecondaryDomains) > 0 {
			if b, err := json.Marshal(req.SecondaryDomains); err == nil {
				secJSON = string(b)
			}
		}
		var s store.SystemSettings
		if err := db.Where("id = ?", "default").First(&s).Error; err != nil && !isMissingRecord(err) {
			errJSON(c, http.StatusInternalServerError, "DATABASE_ERROR", "Failed to query settings")
			return
		}
		s.ID, s.PrimaryDomain, s.SecondaryDomains, s.Organization, s.UpdatedAt = "default", req.PrimaryDomain, secJSON, req.Organization, time.Now()
		for _, pair := range []struct {
			src  *string
			dst  *string
			trim bool
		}{
			{req.StorageType, &s.StorageType, false}, {req.UploadDomain, &s.UploadDomain, true},
			{req.S3Endpoint, &s.S3Endpoint, false}, {req.S3Bucket, &s.S3Bucket, false},
			{req.S3AccessKey, &s.S3AccessKey, false}, {req.S3SecretKey, &s.S3SecretKey, false},
			{req.S3PublicURL, &s.S3PublicURL, true},
		} {
			if pair.src != nil {
				if pair.trim {
					*pair.dst = trimDomainURL(*pair.src)
				} else {
					*pair.dst = *pair.src
				}
			}
		}
		for _, pair := range []struct {
			src string
			dst *string
		}{
			{req.AppleKeyID, &s.AppleKeyID}, {req.AppleIssuerID, &s.AppleIssuerID},
			{req.ApplePrivateKey, &s.ApplePrivateKey}, {req.AppleTeamID, &s.AppleTeamID},
		} {
			if pair.src != "" {
				*pair.dst = pair.src
			}
		}
		if req.BackupIntervalHours != nil {
			if *req.BackupIntervalHours < 1 || *req.BackupIntervalHours > 168 {
				errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "backup_interval_hours must be between 1 and 168")
				return
			}
			s.BackupIntervalHours = *req.BackupIntervalHours
		}
		if req.BackupKeep != nil {
			if *req.BackupKeep < 1 || *req.BackupKeep > 365 {
				errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "backup_keep must be between 1 and 365")
				return
			}
			s.BackupKeep = *req.BackupKeep
		}
		if req.BackupEnabled != nil {
			s.BackupEnabled = *req.BackupEnabled
		}
		if s.BackupEnabled && (s.S3Endpoint == "" || s.S3Bucket == "" || s.S3AccessKey == "" || s.S3SecretKey == "") {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", errBackupNoS3.Error())
			return
		}
		if db.Save(&s).Error != nil {
			errJSON(c, http.StatusInternalServerError, "DATABASE_ERROR", "Failed to save settings")
			return
		}
		okJSON(c, http.StatusOK, buildSettingsResponse(s))
	}
}

func GetUploadConfig(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		s, _ := getCachedSettings(db)
		okJSON(c, http.StatusOK, gin.H{"storage_type": coalesceFirstNonEmpty(s.StorageType, "local"), "upload_domain": s.UploadDomain})
	}
}

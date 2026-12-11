package handlers

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	s3client "github.com/openprx/fenfa/internal/s3"
	"github.com/openprx/fenfa/internal/server/middleware"
	"github.com/openprx/fenfa/internal/store"
)

type uploadParams struct {
	VariantID, ProductID, ProductSlug, ProductName, LegacyAppID string
	Platform, Identifier, Version, Channel, MinOS, Changelog    string
	Build                                                       int64
	IconBase64, Filename, SavedFilePath                         string
	BackfillIdentifier                                          bool
	// ParsedIcon is the icon found in the package; it only fills an empty
	// product icon (HasIcon false). IconBase64, sent with the upload, always applies.
	ParsedIcon string
	HasIcon    bool
}

func parseUploadFormTarget(c *gin.Context, db *gorm.DB) (uploadTarget, *multipart.FileHeader, string, bool) {
	vid := strings.TrimSpace(c.PostForm("variant_id"))
	if vid == "" {
		errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "missing variant_id")
		return uploadTarget{}, nil, "", false
	}
	target, err := loadUploadTarget(db, vid)
	// Admin tokens may target any variant; personal tokens only their products.
	if err == nil && !middleware.PrincipalFrom(c).CanAccessProduct(target.Product.ID) {
		err = errors.New("variant not found")
	}
	if err != nil {
		errJSON(c, http.StatusBadRequest, "BAD_REQUEST", err.Error())
		return uploadTarget{}, nil, "", false
	}
	file, err := c.FormFile("app_file")
	if err != nil {
		errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "missing app_file")
		return uploadTarget{}, nil, "", false
	}
	ext := detectFileExt(file.Filename)
	if !isAllowedVariantFileExt(target.Variant.Platform, ext) {
		errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "file extension mismatch")
		return uploadTarget{}, nil, "", false
	}
	return target, file, ext, true
}

func Upload(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		target, file, _, ok := parseUploadFormTarget(c, db)
		if !ok {
			return
		}
		build, _ := strconv.ParseInt(c.PostForm("build"), 10, 64)
		doUpload(c, db, cfg, file, uploadParams{
			VariantID: target.Variant.ID, ProductID: target.Product.ID, ProductSlug: target.Product.Slug,
			ProductName: target.Product.Name, LegacyAppID: target.LegacyAppID, Platform: target.Variant.Platform,
			Identifier: target.Variant.Identifier, Version: c.PostForm("version"), Build: build,
			Channel: c.PostForm("channel"), MinOS: coalesceFirstNonEmpty(c.PostForm("min_os"), target.Variant.MinOS),
			Changelog: c.PostForm("changelog"), IconBase64: c.PostForm("icon_base64"), HasIcon: target.Product.IconPath != "",
		})
	}
}

func SmartUpload(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		target, file, ext, ok := parseUploadFormTarget(c, db)
		if !ok {
			return
		}
		origTmp, err := os.CreateTemp("", "smart-orig-*"+ext)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "IO", err.Error())
			return
		}
		origPath := origTmp.Name()
		defer os.Remove(origPath)
		src, err := file.Open()
		if err != nil {
			origTmp.Close()
			errJSON(c, http.StatusBadRequest, "BAD_FILE", err.Error())
			return
		}
		_, copyErr := io.Copy(origTmp, src)
		src.Close()
		if cerr := origTmp.Close(); copyErr == nil {
			copyErr = cerr
		}
		if copyErr != nil {
			errJSON(c, http.StatusInternalServerError, "IO", copyErr.Error())
			return
		}

		var parsed gin.H
		if ext == ".apk" {
			parsed, err = parseAPKFromPath(origPath, file.Filename, file.Size)
		} else if ext == ".ipa" {
			parsed, err = parseIPAFromPath(origPath, file.Filename, file.Size)
		}
		if err != nil {
			errJSON(c, http.StatusBadRequest, "PARSE_ERROR", err.Error())
			return
		}
		p := uploadParams{
			VariantID: target.Variant.ID, ProductID: target.Product.ID, ProductSlug: target.Product.Slug,
			ProductName: target.Product.Name, LegacyAppID: target.LegacyAppID, Platform: target.Variant.Platform,
			Identifier: target.Variant.Identifier, MinOS: target.Variant.MinOS, SavedFilePath: origPath,
			HasIcon: target.Product.IconPath != "",
		}
		if p.Platform == "ios" {
			p.Identifier, p.Version = coalesceFirstNonEmpty(strFromMap(parsed, "bundle_id"), p.Identifier), strFromMap(parsed, "version")
			p.Build, _ = strconv.ParseInt(strFromMap(parsed, "build"), 10, 64)
		} else if p.Platform == "android" {
			p.Identifier, p.Version = coalesceFirstNonEmpty(strFromMap(parsed, "package_name"), p.Identifier), strFromMap(parsed, "version_name")
			if v, ok := parsed["version_code"].(int); ok {
				p.Build = int64(v)
			}
			p.MinOS = coalesceFirstNonEmpty(strFromMap(parsed, "min_sdk"), p.MinOS)
		}
		p.MinOS = coalesceFirstNonEmpty(c.PostForm("min_os"), strFromMap(parsed, "min_os"), p.MinOS)
		p.IconBase64, p.ParsedIcon = c.PostForm("icon_base64"), strFromMap(parsed, "icon_base64")
		p.BackfillIdentifier = target.Variant.Identifier == "" && p.Identifier != ""
		p.Version = coalesceFirstNonEmpty(c.PostForm("version"), p.Version)
		if v := c.PostForm("build"); v != "" {
			p.Build, _ = strconv.ParseInt(v, 10, 64)
		}
		p.Channel, p.Changelog = coalesceFirstNonEmpty(c.PostForm("channel"), p.Channel), coalesceFirstNonEmpty(c.PostForm("changelog"), p.Changelog)
		stem := strings.TrimSuffix(filepath.Base(file.Filename), filepath.Ext(filepath.Base(file.Filename)))
		p.Filename = fmt.Sprintf("%s_%s_%s%s", coalesceFirstNonEmpty(sanitizeFilename(stem), "app"), time.Now().Format("20060102_150405"), coalesceFirstNonEmpty(sanitizeFilename(p.Version), "0"), ext)
		doUpload(c, db, cfg, file, p)
	}
}

func sanitizeFilename(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	for strings.Contains(out, "..") {
		out = strings.ReplaceAll(out, "..", "_")
	}
	return strings.Trim(out, ".")
}

func validateRasterIcon(data []byte) bool {
	if len(data) == 0 || len(data) > 5<<20 {
		return false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 ||
		(format != "png" && format != "jpeg" && format != "gif") {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err == nil
}

func safeUploadFilename(raw, ext string) string {
	if raw == "" {
		return "app" + ext
	}
	base := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	stem := base
	if len(base) > len(ext) && strings.EqualFold(base[len(base)-len(ext):], ext) {
		stem = base[:len(base)-len(ext)]
	}
	return coalesceFirstNonEmpty(sanitizeFilename(stem), "app") + ext
}

func hasZipMagicFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var m [4]byte
	n, _ := io.ReadFull(f, m[:])
	return n == 4 && m[0] == 'P' && m[1] == 'K'
}

func doUpload(c *gin.Context, db *gorm.DB, cfg *config.Config, file *multipart.FileHeader, p uploadParams) {
	ext := detectFileExt(file.Filename)
	release := store.Release{
		ID: "rel_" + randHexN(8), AppID: p.LegacyAppID, VariantID: p.VariantID, Version: p.Version, Build: p.Build,
		Channel: p.Channel, MinOS: p.MinOS, Changelog: p.Changelog, FileExt: ext, MimeType: contentTypeForExt(ext),
	}
	appDir := filepath.Join("uploads", p.ProductID, p.VariantID, release.ID)
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		errJSON(c, http.StatusInternalServerError, "IO", err.Error())
		return
	}
	keepLocal := false
	defer func() {
		if !keepLocal {
			_ = os.RemoveAll(appDir)
		}
	}()

	filename := safeUploadFilename(p.Filename, ext)
	destPath := filepath.Join(appDir, filename)
	if filepath.Dir(filepath.Clean(destPath)) != filepath.Clean(appDir) {
		errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid filename")
		return
	}
	preHash, preSize, ok := stageUploadFile(c, file, ext, p.SavedFilePath, destPath)
	if !ok {
		return
	}
	release.FileName = filename
	release.StoragePath = filepath.ToSlash(filepath.Join("uploads", p.ProductID, p.VariantID, release.ID, filename))

	settings, _ := getCachedSettings(db)
	signed, notarized, err := prepareSignedRelease(c.Request.Context(), db, cfg, p.VariantID, p.Platform, destPath, settings)
	if errors.Is(err, errNotNotarized) {
		errJSON(c, http.StatusUnprocessableEntity, "NOT_NOTARIZED", err.Error())
		return
	}
	if err != nil {
		errJSON(c, http.StatusUnprocessableEntity, "SIGNING_FAILED", err.Error())
		return
	}
	release.Notarized = notarized
	if !signed && preHash != "" {
		release.SHA256, release.SizeBytes = preHash, preSize
	} else if release.SHA256, release.SizeBytes, err = hashReleaseFile(destPath); err != nil {
		errJSON(c, http.StatusInternalServerError, "IO", err.Error())
		return
	}

	var profile *store.ProvisioningProfile
	if p.Platform == "ios" {
		profile = readProvisioningProfile(release.ID, destPath)
	}
	iconData := extractUploadIcon(c, p, destPath, ext)

	var uploadedS3 *s3client.Client
	var uploadedS3Key string
	if cfg.Server.PrivateS3 && settings.StorageType == "s3" {
		if _, err := privateS3Client(settings); err != nil {
			errJSON(c, http.StatusServiceUnavailable, "S3", err.Error())
			return
		}
	}
	if settings.StorageType == "s3" && settings.S3Endpoint != "" && settings.S3Bucket != "" && settings.S3AccessKey != "" && settings.S3SecretKey != "" {
		s3c := s3client.NewClient(settings.S3Endpoint, settings.S3Bucket, settings.S3AccessKey, settings.S3SecretKey)
		s3Key := fmt.Sprintf("uploads/%s/%s/%s/%s", p.ProductID, p.VariantID, release.ID, filename)
		f, err := os.Open(destPath)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "IO", "failed to read file for S3 upload")
			return
		}
		err = s3c.Upload(c.Request.Context(), s3Key, f, release.MimeType)
		f.Close()
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "S3", err.Error())
			return
		}
		uploadedS3, uploadedS3Key, release.StoragePath = s3c, s3Key, "s3://"+s3Key
	}

	release.CreatedAt = time.Now()
	dc := cacheFor(db)
	if dc != nil {
		dc.writeMu.Lock()
	}
	txErr := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&release).Error; err != nil {
			return err
		}
		if profile != nil {
			if err := tx.Create(profile).Error; err != nil {
				return err
			}
		}
		if p.BackfillIdentifier {
			return tx.Model(&store.Variant{}).Where("id = ? AND identifier = ''", p.VariantID).Update("identifier", p.Identifier).Error
		}
		return nil
	})
	if txErr == nil {
		if len(iconData) > 0 {
			iconPath := filepath.ToSlash(filepath.Join("uploads", p.ProductID, "icon.png"))
			if os.MkdirAll(filepath.Dir(iconPath), 0o755) == nil && os.WriteFile(iconPath, iconData, 0o644) == nil {
				_ = db.Model(&store.Product{}).Where("id = ?", p.ProductID).Update("icon_path", iconPath).Error
				if p.LegacyAppID != "" {
					_ = db.Model(&store.App{}).Where("id = ?", p.LegacyAppID).Update("icon_path", iconPath).Error
				}
			}
		}
		_ = db.Create(&store.Event{Type: "upload", AppID: p.LegacyAppID, VariantID: p.VariantID, ReleaseID: release.ID, IP: c.ClientIP(), UA: c.Request.UserAgent()}).Error
	}
	if dc != nil {
		dc.writeMu.Unlock()
	}
	if txErr != nil {
		if uploadedS3 != nil {
			_ = uploadedS3.Delete(c.Request.Context(), uploadedS3Key)
		}
		errJSON(c, http.StatusInternalServerError, "DB", txErr.Error())
		return
	}
	keepLocal = uploadedS3 == nil

	if keepLocal {
		meta := map[string]any{
			"app_id": p.LegacyAppID, "product_id": p.ProductID, "variant_id": p.VariantID, "release_id": release.ID,
			"platform": p.Platform, "identifier": p.Identifier, "version": p.Version, "build": p.Build, "min_os": p.MinOS,
			"size": release.SizeBytes, "sha256": release.SHA256, "changelog": p.Changelog, "uploaded_by": "api", "uploaded_at": time.Now().UTC(),
		}
		if mf, err := os.Create(filepath.Join(appDir, "meta.json")); err == nil {
			_ = json.NewEncoder(mf).Encode(meta)
			_ = mf.Close()
		} else {
			log.Printf("[upload] WARN: failed to write meta.json: %v", err)
		}
	}
	var product store.Product
	if err := db.Select("retain_releases").Where("id = ?", p.ProductID).First(&product).Error; err != nil {
		log.Printf("[upload] WARN: retention skipped: %v", err)
	} else if err := pruneVariantReleases(db, p.VariantID, release.ID, product.RetainReleases); err != nil {
		log.Printf("[upload] WARN: retention failed for variant %s: %v", p.VariantID, err)
	}

	domains := resolvePublicDomains(c, db, cfg)
	key := coalesceFirstNonEmpty(p.ProductSlug, p.ProductID)
	manifestURL := domains.Primary + "/ios/" + release.ID + "/manifest.plist"
	okJSON(c, http.StatusCreated, gin.H{
		"app":     gin.H{"id": p.LegacyAppID, "name": p.ProductName, "platform": p.Platform, "bundle_id": p.Identifier, "product_id": p.ProductID, "variant_id": p.VariantID},
		"release": gin.H{"id": release.ID, "version": release.Version, "build": release.Build, "created_at": release.CreatedAt, "notarized": release.Notarized},
		"urls": gin.H{
			"page": domains.Primary + "/products/" + key, "release_page": fmt.Sprintf("%s/products/%s?r=%s&variant=%s", domains.Primary, key, release.ID, p.VariantID),
			"download": domains.DownloadBase + "/d/" + release.ID, "ios_manifest": manifestURL,
			"ios_install": "itms-services://?action=download-manifest&url=" + url.QueryEscape(manifestURL),
		},
	})
}

func stageUploadFile(c *gin.Context, file *multipart.FileHeader, ext, savedPath, destPath string) (string, int64, bool) {
	if savedPath != "" {
		if requiresZipMagic(ext) && !hasZipMagicFile(savedPath) {
			errJSON(c, http.StatusBadRequest, "BAD_FILE", "invalid archive")
			return "", 0, false
		}
		if os.Rename(savedPath, destPath) != nil {
			if err := copyFile(savedPath, destPath); err != nil {
				errJSON(c, http.StatusInternalServerError, "IO", err.Error())
				return "", 0, false
			}
			_ = os.Remove(savedPath)
		}
		return "", 0, true
	}
	src, err := file.Open()
	if err != nil {
		errJSON(c, http.StatusBadRequest, "BAD_FILE", "failed to open uploaded file")
		return "", 0, false
	}
	defer src.Close()
	var reader io.Reader = src
	if requiresZipMagic(ext) {
		var magic [4]byte
		if n, _ := io.ReadFull(src, magic[:]); n < 4 || magic[0] != 'P' || magic[1] != 'K' {
			errJSON(c, http.StatusBadRequest, "BAD_FILE", "invalid archive")
			return "", 0, false
		}
		reader = io.MultiReader(bytes.NewReader(magic[:]), src)
	}
	dest, err := os.Create(destPath)
	if err != nil {
		errJSON(c, http.StatusInternalServerError, "IO", err.Error())
		return "", 0, false
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dest, h), reader)
	if closeErr := dest.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		errJSON(c, http.StatusInternalServerError, "IO", err.Error())
		return "", 0, false
	}
	return hex.EncodeToString(h.Sum(nil)), n, true
}

// extractUploadIcon returns the product icon to store: the one sent with the
// upload, or else one found in the package while the product has no icon yet,
// so a release never replaces an icon that is already set.
func extractUploadIcon(c *gin.Context, p uploadParams, destPath, ext string) []byte {
	decode := func(iconB64 string) []byte {
		if i := strings.Index(iconB64, "base64,"); i >= 0 {
			iconB64 = iconB64[i+7:]
		}
		if data, err := base64.StdEncoding.DecodeString(iconB64); err == nil && validateRasterIcon(data) {
			return data
		}
		return nil
	}
	if p.IconBase64 != "" {
		return decode(p.IconBase64)
	}
	if p.HasIcon {
		return nil
	}
	if p.ParsedIcon != "" {
		return decode(p.ParsedIcon)
	}
	if ext == ".dmg" || ext == ".exe" {
		return desktopPackageIcon(c.Request.Context(), destPath, ext)
	}
	return nil
}

func hashReleaseFile(filename string) (string, int64, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

type uploadTarget struct {
	Product     store.Product
	Variant     store.Variant
	LegacyAppID string
}

func loadUploadTarget(db *gorm.DB, variantID string) (uploadTarget, error) {
	var v store.Variant
	if err := db.Where("id = ?", variantID).First(&v).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return uploadTarget{}, fmt.Errorf("variant not found")
		}
		return uploadTarget{}, err
	}
	var p store.Product
	if err := db.Where("id = ?", v.ProductID).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return uploadTarget{}, fmt.Errorf("product not found")
		}
		return uploadTarget{}, err
	}
	t := uploadTarget{Product: p, Variant: v}
	if v.LegacyAppID != nil {
		t.LegacyAppID = *v.LegacyAppID
	}
	return t, nil
}

func detectFileExt(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, ext := range []string{".tar.gz", ".appimage", ".ipa", ".apk", ".dmg", ".pkg", ".exe", ".msi", ".deb", ".rpm", ".zip"} {
		if strings.HasSuffix(lower, ext) {
			return ext
		}
	}
	return strings.ToLower(filepath.Ext(lower))
}

var allowedPlatformExts = map[string]map[string]struct{}{
	"ios": {".ipa": {}}, "android": {".apk": {}}, "macos": {".dmg": {}, ".pkg": {}, ".zip": {}},
	"windows": {".exe": {}, ".msi": {}, ".zip": {}}, "linux": {".appimage": {}, ".deb": {}, ".rpm": {}, ".tar.gz": {}, ".zip": {}},
}

func isAllowedVariantFileExt(platform, ext string) bool {
	_, ok := allowedPlatformExts[strings.ToLower(platform)][strings.ToLower(ext)]
	return ok
}

func requiresZipMagic(ext string) bool {
	ext = strings.ToLower(ext)
	return ext == ".ipa" || ext == ".apk" || ext == ".zip"
}

var extContentTypes = map[string]string{
	".apk": "application/vnd.android.package-archive", ".dmg": "application/x-apple-diskimage",
	".exe": "application/vnd.microsoft.portable-executable", ".msi": "application/x-msi",
	".deb": "application/vnd.debian.binary-package", ".rpm": "application/x-rpm",
	".tar.gz": "application/gzip", ".zip": "application/zip",
}

func contentTypeForExt(ext string) string {
	if ct, ok := extContentTypes[strings.ToLower(ext)]; ok {
		return ct
	}
	return "application/octet-stream"
}

func coalesceFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func readProvisioningProfile(releaseID, ipaPath string) *store.ProvisioningProfile {
	zr, err := zip.OpenReader(ipaPath)
	if err != nil {
		return nil
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "Payload/") && strings.Count(f.Name, "/") == 2 && strings.HasSuffix(f.Name, ".app/embedded.mobileprovision") {
			return parseProvisioningProfileToStore(releaseID, readZipLimited(f, maxArchiveMemberBytes))
		}
	}
	return nil
}

func parseProvisioningProfileToStore(releaseID string, provisionData []byte) *store.ProvisioningProfile {
	p := parseMobileProvisionRaw(provisionData)
	if p == nil {
		return nil
	}
	sp := store.ProvisioningProfile{
		ID: "prof_" + randHexN(8), ReleaseID: releaseID, CreatedAt: time.Now(),
		UUID: p.UUID, Name: p.Name, AppIDName: p.AppIDName, AppIDPrefix: p.AppIDPrefix,
		TeamID: p.TeamID, TeamName: p.TeamName, BundleID: p.BundleID, Platform: p.Platform,
		ProfileType: p.ProfileType, ProvisionsAllDevices: p.ProvisionsAllDevices,
		CreationDate: p.CreationDate, ExpirationDate: p.ExpirationDate,
	}
	marshalField := func(v any) string {
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return ""
	}
	if p.Entitlements != nil {
		sp.Entitlements = marshalField(p.Entitlements)
	}
	if len(p.ProvisionedDevices) > 0 {
		sp.ProvisionedDevices = marshalField(p.ProvisionedDevices)
	}
	if len(p.Certificates) > 0 {
		sp.Certificates = marshalField(p.Certificates)
	}
	return &sp
}

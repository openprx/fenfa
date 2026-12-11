package handlers

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server/middleware"
	"github.com/openprx/fenfa/internal/store"
)

func Healthz(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		sqlDB, err := db.DB()
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		if err := sqlDB.Ping(); err != nil {
			errJSON(c, http.StatusServiceUnavailable, "DB_DOWN", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"status": "ok"})
	}
}

func WhoAmI() gin.HandlerFunc {
	return func(c *gin.Context) {
		p := middleware.PrincipalFrom(c)
		data := gin.H{"scope": p.Scope(), "scopes": p.Scopes()}
		if p.TokenID != "" {
			ids := make([]string, 0, len(p.Products))
			for id := range p.Products {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			data["token_id"], data["name"], data["product_ids"] = p.TokenID, p.Name, ids
		}
		okJSON(c, http.StatusOK, data)
	}
}

func AppIcon(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.Param("appID")
		serveCachedIcon(c, db, "icon:a:"+id, func() (string, bool) {
			var app store.App
			if db.Select("id, icon_path, published").Where("id = ?", id).First(&app).Error != nil || !app.Published {
				return "", false
			}
			return coalesceFirstNonEmpty(app.IconPath, filepath.ToSlash(filepath.Join("uploads", app.ID, "icon.png"))), true
		})
	}
}

func ProductIcon(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.Param("productID")
		serveCachedIcon(c, db, "icon:p:"+id, func() (string, bool) {
			var p store.Product
			if db.Select("id, icon_path, published").Where("id = ?", id).First(&p).Error != nil || !p.Published {
				return "", false
			}
			return coalesceFirstNonEmpty(p.IconPath, filepath.ToSlash(filepath.Join("uploads", p.ID, "icon.png"))), true
		})
	}
}

func serveCachedIcon(c *gin.Context, db *gorm.DB, key string, resolve func() (string, bool)) {
	ci, gen, ok := cacheGet[cachedIcon](db, key)
	if !ok {
		iconPath, found := resolve()
		if !found {
			c.Status(http.StatusNotFound)
			return
		}
		b, err := os.ReadFile(iconPath)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		ci = cachedIcon{data: b, contentType: safeIconContentType(b), etag: sha256ETag(b)}
		cachePut(db, key, gen, ci)
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("ETag", ci.etag)
	if c.GetHeader("If-None-Match") == ci.etag {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, ci.contentType, ci.data)
}

func safeContentDisposition(filename string) string {
	base := filepath.Base(filename)
	if base == "" || base == "." || base == "/" {
		base = "download"
	}
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": base}); v != "" {
		return v
	}
	return "attachment"
}

// downloadFilename names a download "<product>-<version>(<build>)-<platform>-<arch><ext>",
// e.g. iSlate-Canary-0.2.0(65)-macOS-arm64.dmg, whatever the uploaded file was called.
// A non-ASCII product name falls back to the slug: some in-app browsers ignore
// the RFC 5987 filename* that a non-ASCII name needs and save as "rel_xxx".
func downloadFilename(p store.Product, v store.Variant, r store.Release, ext string) string {
	name := filenamePart(p.Name)
	if strings.IndexFunc(name, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		name = ""
	}
	version := filenamePart(r.Version)
	if r.Build > 0 {
		version += "(" + strconv.FormatInt(r.Build, 10) + ")"
	}
	parts := []string{coalesceFirstNonEmpty(name, filenamePart(p.Slug)), version,
		coalesceFirstNonEmpty(platformNames[v.Platform], filenamePart(v.Platform)), filenamePart(v.Arch)}
	kept := parts[:0]
	for _, s := range parts {
		if s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, "-") + ext
}

// filenamePart keeps letters of any script, digits, '.', '_' and '-', and turns
// each run of anything else (spaces, slashes, quotes) into one '-'.
func filenamePart(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-')
	})
	return strings.Trim(strings.Join(words, "-"), ".-")
}

func Download(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var rel store.Release
		if db.Where("id = ?", c.Param("releaseID")).First(&rel).Error != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "release not found")
			return
		}
		ext := coalesceFirstNonEmpty(rel.FileExt, detectFileExt(rel.StoragePath))
		filename := rel.StoragePath
		if ctx, err := loadReleaseVariantContext(db, rel); err == nil {
			if !ctx.Product.Published || !ctx.Variant.Published {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not published")
				return
			}
			if !requireFileAccess(c, db, ctx.Product) {
				return
			}
			filename = downloadFilename(ctx.Product, ctx.Variant, rel, ext)
		} else if rel.AppID != "" {
			var app store.App
			if db.Where("id = ?", rel.AppID).First(&app).Error != nil || !app.Published || legacyAppLocked(db, app.ID) {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "app not published")
				return
			}
		} else {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not found")
			return
		}

		recordDownload := func() {
			_ = db.Transaction(func(tx *gorm.DB) error {
				// Raw SQL on purpose: it skips the cache-invalidation callbacks, so a
				// download does not flush every cached page. Cached download counts
				// lag by at most cacheTTL.
				_ = tx.Exec("UPDATE releases SET download_count = download_count + 1 WHERE id = ?", rel.ID).Error
				return tx.Create(&store.Event{Type: "download", AppID: rel.AppID, VariantID: rel.VariantID, ReleaseID: rel.ID, IP: c.ClientIP(), UA: c.Request.UserAgent()}).Error
			})
		}
		probe := cfg.Server.LANCache.Origin != "" && c.Query("lan") == "probe"
		if strings.HasPrefix(rel.StoragePath, "s3://") {
			settings, _ := getCachedSettings(db)
			if cfg.Server.PrivateS3 {
				downloadPrivateS3(c, cfg, rel, settings, filename, recordDownload)
				return
			}
			if settings.S3PublicURL == "" {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "S3 public URL not configured")
				return
			}
			recordDownload()
			c.Redirect(http.StatusFound, strings.TrimRight(settings.S3PublicURL, "/")+"/"+strings.TrimPrefix(rel.StoragePath, "s3://"))
			return
		}
		if probe {
			c.Header("Cache-Control", "no-store")
			c.Status(http.StatusNoContent)
			return
		}
		if _, err := os.Stat(rel.StoragePath); err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "file missing")
			return
		}
		c.Header("Content-Type", contentTypeForExt(ext))
		c.Header("Content-Disposition", safeContentDisposition(filename))
		c.Header("Cache-Control", "no-transform")
		recordDownload()
		c.File(rel.StoragePath)
	}
}

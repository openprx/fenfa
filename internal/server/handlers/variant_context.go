package handlers

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/store"
)

type releaseVariantContext struct {
	Variant store.Variant
	Product store.Product
}

func okJSON(c *gin.Context, status int, data any) { c.JSON(status, gin.H{"ok": true, "data": data}) }
func errJSON(c *gin.Context, status int, code, msg string) {
	c.JSON(status, gin.H{"ok": false, "error": gin.H{"code": code, "message": msg}})
}

func loadReleaseVariantContext(db *gorm.DB, rel store.Release) (releaseVariantContext, error) {
	if rel.VariantID == "" {
		return releaseVariantContext{}, gorm.ErrRecordNotFound
	}
	return loadVariantProductContext(db, rel.VariantID)
}

func loadVariantProductContext(db *gorm.DB, variantID string) (releaseVariantContext, error) {
	var v store.Variant
	if err := db.Where("id = ?", variantID).First(&v).Error; err != nil {
		return releaseVariantContext{}, err
	}
	var p store.Product
	return releaseVariantContext{Variant: v, Product: p}, db.Where("id = ?", v.ProductID).First(&p).Error
}

func isMissingRecord(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }

func randHexN(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// xmlEscapeText produces valid XML 1.0 character data, replacing illegal control chars.
func xmlEscapeText(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// safeCSVCell neutralizes spreadsheet formula injection on leading =, +, -, @, tab, CR.
func safeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '@', '\t', '\r':
		return "'" + s
	case '-':
		if len(s) == 1 || s[1] < '0' || s[1] > '9' {
			return "'" + s
		}
	}
	return s
}

type cachedIcon struct {
	data        []byte
	contentType string
	etag        string
}

type cachedManifest struct {
	status                                  int
	errMsg, relID, bundleID, version, title string
}

type cachedElig struct {
	found, expired, allDevices bool
	udids                      map[string]struct{}
}

type dbReadCache struct {
	mu      sync.RWMutex
	writeMu sync.Mutex
	entries map[string]any
}

var dbCaches sync.Map // *sql.DB -> *dbReadCache

func cacheFor(db *gorm.DB) *dbReadCache {
	sqlDB, err := db.DB()
	if err != nil || sqlDB == nil {
		return nil
	}
	if v, ok := dbCaches.Load(sqlDB); ok {
		return v.(*dbReadCache)
	}
	c := &dbReadCache{}
	actual, loaded := dbCaches.LoadOrStore(sqlDB, c)
	if !loaded {
		inv := func(*gorm.DB) { c.invalidate() }
		_ = db.Callback().Create().After("gorm:create").Register("fenfa:cache_inv_create", inv)
		_ = db.Callback().Update().After("gorm:update").Register("fenfa:cache_inv_update", inv)
		_ = db.Callback().Delete().After("gorm:delete").Register("fenfa:cache_inv_delete", inv)
	}
	return actual.(*dbReadCache)
}

func (c *dbReadCache) invalidate() {
	if c != nil {
		c.mu.Lock()
		c.entries = nil
		c.mu.Unlock()
	}
}

func cacheGet[V any](db *gorm.DB, key string) (V, bool) {
	var zero V
	dc := cacheFor(db)
	if dc == nil {
		return zero, false
	}
	dc.mu.RLock()
	v, ok := dc.entries[key]
	dc.mu.RUnlock()
	if !ok {
		return zero, false
	}
	typed, ok := v.(V)
	return typed, ok
}

func cachePut[V any](db *gorm.DB, key string, val V) {
	dc := cacheFor(db)
	if dc == nil {
		return
	}
	dc.mu.Lock()
	if dc.entries == nil {
		dc.entries = make(map[string]any)
	}
	dc.entries[key] = val
	dc.mu.Unlock()
}

func getCachedSettings(db *gorm.DB) (store.SystemSettings, bool) {
	if s, ok := cacheGet[store.SystemSettings](db, "settings"); ok {
		return s, true
	}
	var s store.SystemSettings
	if db.Where("id = ?", "default").First(&s).Error != nil {
		return store.SystemSettings{}, false
	}
	cachePut(db, "settings", s)
	return s, true
}

func sha256ETag(b []byte) string {
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func safeIconContentType(b []byte) string {
	ct := http.DetectContentType(b)
	if ct == "image/png" || ct == "image/jpeg" || ct == "image/gif" || ct == "image/webp" || (strings.HasPrefix(ct, "image/") && ct != "image/svg+xml") {
		return ct
	}
	return "image/png"
}

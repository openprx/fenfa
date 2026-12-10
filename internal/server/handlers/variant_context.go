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
	"time"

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
	productID                               string
	locked                                  bool // the product is not public: check access on every request
}

type cachedElig struct {
	found, storeOnly, allDevices bool
	expiresAt                    time.Time
	udids                        map[string]struct{}
}

const (
	cacheTTL        = 30 * time.Second
	cacheMaxEntries = 4096
)

// dbReadCache memoizes read-mostly lookups for one database. GORM creates,
// updates, and deletes drop every entry, except writes to the events table,
// which no cached payload reads. The TTL bounds staleness for writes that skip
// GORM callbacks (the download counter), and the entry cap bounds memory for
// keys derived from request input such as the Host header.
type dbReadCache struct {
	mu      sync.RWMutex
	writeMu sync.Mutex
	entries map[string]any
	born    time.Time
	gen     uint64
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
		inv := func(tx *gorm.DB) {
			if tx.Statement.Table != "events" {
				c.invalidate()
			}
		}
		_ = db.Callback().Create().After("gorm:create").Register("fenfa:cache_inv_create", inv)
		_ = db.Callback().Update().After("gorm:update").Register("fenfa:cache_inv_update", inv)
		_ = db.Callback().Delete().After("gorm:delete").Register("fenfa:cache_inv_delete", inv)
	}
	return actual.(*dbReadCache)
}

func (c *dbReadCache) invalidate() {
	c.mu.Lock()
	c.entries = nil
	c.gen++
	c.mu.Unlock()
}

// cacheGet returns the cached value and the cache generation. On a miss, read
// the database after this call and pass the generation to cachePut.
func cacheGet[V any](db *gorm.DB, key string) (V, uint64, bool) {
	var zero V
	dc := cacheFor(db)
	if dc == nil {
		return zero, 0, false
	}
	dc.mu.RLock()
	defer dc.mu.RUnlock()
	if time.Since(dc.born) > cacheTTL {
		return zero, dc.gen, false
	}
	typed, ok := dc.entries[key].(V)
	return typed, dc.gen, ok
}

// cachePut stores val only if nothing was invalidated since cacheGet returned
// gen, so a read that raced with a write never caches the pre-write state.
func cachePut[V any](db *gorm.DB, key string, gen uint64, val V) {
	dc := cacheFor(db)
	if dc == nil {
		return
	}
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if dc.gen != gen {
		return
	}
	if dc.entries == nil || len(dc.entries) >= cacheMaxEntries || time.Since(dc.born) > cacheTTL {
		dc.entries, dc.born = make(map[string]any), time.Now()
	}
	dc.entries[key] = val
}

func getCachedSettings(db *gorm.DB) (store.SystemSettings, bool) {
	s, gen, ok := cacheGet[store.SystemSettings](db, "settings")
	if ok {
		return s, true
	}
	if db.Where("id = ?", "default").First(&s).Error != nil {
		return store.SystemSettings{}, false
	}
	cachePut(db, "settings", gen, s)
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

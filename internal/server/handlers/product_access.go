package handlers

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

const (
	accessPublic   = "public"
	accessPassword = "password"
	accessLink     = "link"

	passwordGrantTTL = 30 * 24 * time.Hour
	// fileGrantTTL bounds the signed "a" parameter on download and manifest
	// URLs. iOS fetches those without the browser's cookies.
	fileGrantTTL     = 24 * time.Hour
	passwordIter     = 600_000
	accessCookiePref = "fenfa_access_"
	grantKeyName     = "access-grant"
)

// productAccessMode treats the empty mode of older rows as public.
func productAccessMode(p store.Product) string {
	if p.AccessMode == "" {
		return accessPublic
	}
	return p.AccessMode
}

func isPublicProduct(p store.Product) bool { return productAccessMode(p) == accessPublic }

func hashAccessPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, password, salt, passwordIter, 32)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", passwordIter, enc.EncodeToString(salt), enc.EncodeToString(dk)), nil
}

func checkAccessPassword(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	enc := base64.RawStdEncoding
	salt, err2 := enc.DecodeString(parts[2])
	want, err3 := enc.DecodeString(parts[3])
	if err != nil || err2 != nil || err3 != nil || iter <= 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// grantKey returns the HMAC key for access grants, creating it on first use.
func grantKey(db *gorm.DB) ([]byte, error) {
	key, gen, ok := cacheGet[[]byte](db, "key:"+grantKeyName)
	if ok {
		return key, nil
	}
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return nil, err
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&store.ServerKey{Name: grantKeyName, Value: fresh}).Error; err != nil {
		return nil, err
	}
	var row store.ServerKey
	if err := db.Where("name = ?", grantKeyName).First(&row).Error; err != nil {
		return nil, err
	}
	cachePut(db, "key:"+grantKeyName, gen, row.Value)
	return row.Value, nil
}

// accessGrant lets one browser see a non-public product. Source is "p" for a
// password grant or the ID of the share link that issued it. Its wire form is
// "<product>.<source>.<version>.<expiry unix>.<base64url HMAC-SHA256>".
type accessGrant struct {
	ProductID, Source string
	Version           int64
	Expires           time.Time
}

func (g accessGrant) payload() string {
	return fmt.Sprintf("%s.%s.%d.%d", g.ProductID, g.Source, g.Version, g.Expires.Unix())
}

func signGrant(key []byte, g accessGrant) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(g.payload()))
	return g.payload() + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// parseGrant checks the signature and expiry only; validGrant checks that the
// grant still matches the product and its share link.
func parseGrant(key []byte, raw string, now time.Time) (accessGrant, bool) {
	parts := strings.Split(raw, ".")
	if len(parts) != 5 {
		return accessGrant{}, false
	}
	ver, err := strconv.ParseInt(parts[2], 10, 64)
	exp, err2 := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || err2 != nil {
		return accessGrant{}, false
	}
	g := accessGrant{ProductID: parts[0], Source: parts[1], Version: ver, Expires: time.Unix(exp, 0)}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(g.payload()))
	sig, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil || !hmac.Equal(sig, m.Sum(nil)) || !now.Before(g.Expires) {
		return accessGrant{}, false
	}
	return g, true
}

func validGrant(db *gorm.DB, p store.Product, g accessGrant, now time.Time) (bool, error) {
	if g.ProductID != p.ID {
		return false, nil
	}
	if g.Source == "p" {
		return productAccessMode(p) == accessPassword && g.Version == p.AccessVersion, nil
	}
	var n int64
	err := db.Model(&store.ShareLink{}).Where("id = ? AND product_id = ? AND expires_at > ?", g.Source, p.ID, now).Count(&n).Error
	return n > 0, err
}

// productAccess reports whether the request may open p's install page and
// files. For a non-public product it also returns the grant, so links in the
// response can carry a signed "a" parameter. The grant comes from the
// product's cookie or from the "a" query parameter.
func productAccess(c *gin.Context, db *gorm.DB, p store.Product) (bool, *accessGrant, error) {
	if isPublicProduct(p) {
		return true, nil, nil
	}
	key, err := grantKey(db)
	if err != nil {
		return false, nil, err
	}
	now := time.Now()
	cookie, _ := c.Cookie(accessCookiePref + p.ID)
	for _, raw := range []string{cookie, c.Query("a")} {
		if raw == "" {
			continue
		}
		g, ok := parseGrant(key, raw, now)
		if !ok {
			continue
		}
		valid, err := validGrant(db, p, g, now)
		if err != nil {
			return false, nil, err
		}
		if valid {
			return true, &g, nil
		}
	}
	return false, nil, nil
}

// fileGrantParam returns the "a" parameter for file URLs: a copy of g that
// expires within fileGrantTTL.
func fileGrantParam(db *gorm.DB, g *accessGrant) (string, error) {
	if g == nil {
		return "", nil
	}
	key, err := grantKey(db)
	if err != nil {
		return "", err
	}
	fg := *g
	if limit := time.Now().Add(fileGrantTTL); fg.Expires.After(limit) {
		fg.Expires = limit
	}
	return signGrant(key, fg), nil
}

func withGrantParam(link, a string) string {
	if a == "" {
		return link
	}
	sep := "?"
	if strings.Contains(link, "?") {
		sep = "&"
	}
	return link + sep + "a=" + url.QueryEscape(a)
}

// requireFileAccess writes an error and reports false when the request may
// not fetch p's files.
func requireFileAccess(c *gin.Context, db *gorm.DB, p store.Product) bool {
	allowed, _, err := productAccess(c, db, p)
	if err != nil {
		errJSON(c, http.StatusInternalServerError, "DB", "failed to check access")
		return false
	}
	if !allowed {
		c.Header("Cache-Control", "no-store")
		errJSON(c, http.StatusForbidden, "ACCESS_REQUIRED", "open the install page to get this file")
		return false
	}
	return true
}

// legacyAppLocked reports whether the product migrated from a legacy app is
// not public. Legacy app endpoints serve public products only.
func legacyAppLocked(db *gorm.DB, appID string) bool {
	var p store.Product
	if db.Select("id, access_mode").Where("legacy_app_id = ?", appID).Limit(1).Find(&p).Error != nil {
		return true
	}
	return p.ID != "" && !isPublicProduct(p)
}

// writeAccessRequired answers a locked product with its mode, name, and icon
// so the install page can show the right gate.
func writeAccessRequired(c *gin.Context, p store.Product, iconURL string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": gin.H{
		"code": "ACCESS_REQUIRED", "message": "this install page requires a password or a share link",
		"mode": productAccessMode(p), "product": gin.H{"name": p.Name, "icon_url": iconURL},
	}})
}

// ProductUnlock exchanges a password or share link token for a grant cookie.
func ProductUnlock(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		var in struct {
			Password string `json:"password"`
			Share    string `json:"share"`
		}
		if c.ShouldBindJSON(&in) != nil || (in.Password == "") == (in.Share == "") {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "provide either password or share")
			return
		}
		p, err := findProductForKey(db, c.Param("productID"))
		if err != nil || !p.Published {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		if isPublicProduct(p) {
			okJSON(c, http.StatusOK, gin.H{"unlocked": true})
			return
		}
		now := time.Now()
		g := accessGrant{ProductID: p.ID, Version: p.AccessVersion, Expires: now.Add(passwordGrantTTL)}
		if in.Share != "" {
			var link store.ShareLink
			err := db.Where("token = ? AND product_id = ?", in.Share, p.ID).Limit(1).Find(&link).Error
			if err != nil {
				errJSON(c, http.StatusInternalServerError, "DB", "share link lookup failed")
				return
			}
			if link.ID == "" || !now.Before(link.ExpiresAt) {
				errJSON(c, http.StatusForbidden, "SHARE_LINK_INVALID", "share link is invalid or expired")
				return
			}
			g.Source = link.ID
			if link.ExpiresAt.Before(g.Expires) {
				g.Expires = link.ExpiresAt
			}
		} else {
			if productAccessMode(p) != accessPassword || !checkAccessPassword(p.PasswordHash, in.Password) {
				errJSON(c, http.StatusForbidden, "WRONG_PASSWORD", "wrong password")
				return
			}
			g.Source = "p"
		}
		key, err := grantKey(db)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "could not issue access")
			return
		}
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(accessCookiePref+p.ID, signGrant(key, g), int(time.Until(g.Expires).Seconds()), "/", "", requestScheme(c.Request) == "https", true)
		okJSON(c, http.StatusOK, gin.H{"unlocked": true, "expires_at": g.Expires})
	}
}

// applyAccessInput validates an access mode and password change and adds it
// to updates. Changing either bumps AccessVersion, ending password grants.
func applyAccessInput(p store.Product, mode, password *string, updates map[string]any) error {
	newMode, newHash := productAccessMode(p), p.PasswordHash
	if mode != nil {
		switch *mode {
		case accessPublic, accessPassword, accessLink:
			newMode = *mode
		default:
			return inputError("access_mode must be public, password, or link")
		}
	}
	if password != nil {
		newHash = ""
		if *password != "" {
			if len(*password) > 128 {
				return inputError("password must be at most 128 characters")
			}
			h, err := hashAccessPassword(*password)
			if err != nil {
				return err
			}
			newHash = h
		}
	}
	if newMode == accessPassword && newHash == "" {
		return inputError("password access requires a password")
	}
	if newMode != productAccessMode(p) || password != nil {
		updates["access_mode"], updates["password_hash"] = newMode, newHash
		updates["access_version"] = gorm.Expr("access_version + 1")
	}
	return nil
}

func shareLinkPayload(l store.ShareLink, d publicDomains, productKey string, now time.Time) gin.H {
	return gin.H{
		"id": l.ID, "label": l.Label, "expires_at": l.ExpiresAt, "created_at": l.CreatedAt,
		"expired": !now.Before(l.ExpiresAt), "url": d.Primary + "/products/" + productKey + "?s=" + l.Token,
	}
}

func AdminListShareLinks(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var links []store.ShareLink
		if err := db.Where("product_id = ?", p.ID).Order("created_at desc").Find(&links).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		d, now := resolvePublicDomains(c, db, cfg), time.Now()
		items := make([]gin.H, 0, len(links))
		for _, l := range links {
			items = append(items, shareLinkPayload(l, d, productPathKey(p), now))
		}
		okJSON(c, http.StatusOK, gin.H{"items": items})
	}
}

func AdminCreateShareLink(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in struct {
			Days  int    `json:"days"`
			Label string `json:"label"`
		}
		if c.ShouldBindJSON(&in) != nil || in.Days < 1 || in.Days > 365 || len([]rune(strings.TrimSpace(in.Label))) > 128 {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "days must be 1 to 365 and label at most 128 characters")
			return
		}
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		now := time.Now()
		l := store.ShareLink{
			ID: "shl_" + randHexN(8), ProductID: p.ID, Token: randHexN(16), Label: strings.TrimSpace(in.Label),
			ExpiresAt: now.Add(time.Duration(in.Days) * 24 * time.Hour), CreatedAt: now,
		}
		if err := db.Create(&l).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusCreated, gin.H{"link": shareLinkPayload(l, resolvePublicDomains(c, db, cfg), productPathKey(p), now)})
	}
}

func AdminDeleteShareLink(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		res := db.Where("id = ? AND product_id = ?", c.Param("linkID"), p.ID).Delete(&store.ShareLink{})
		if res.Error != nil {
			errJSON(c, http.StatusInternalServerError, "DB", res.Error.Error())
			return
		}
		if res.RowsAffected == 0 {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "share link not found")
			return
		}
		okJSON(c, http.StatusOK, gin.H{"deleted": true})
	}
}

package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

var (
	adminScopes  = []string{"upload", "admin"}
	uploadScopes = []string{"upload"}
)

func matchAnyToken(list []string, token string) bool {
	if token == "" {
		return false
	}
	tb := []byte(token)
	matched := 0
	for _, t := range list {
		if t != "" && subtle.ConstantTimeCompare([]byte(t), tb) == 1 {
			matched = 1
		}
	}
	return matched == 1
}

// RequireToken checks X-Auth-Token header against config tokens by scope.
func RequireToken(cfg *config.Config, scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader("X-Auth-Token")
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"ok": false, "error": gin.H{"code": "UNAUTHORIZED", "message": "missing token"}})
			return
		}
		if !allowedScope(cfg, scope, token) {
			msg := "invalid token"
			if strings.HasPrefix(token, PersonalTokenPrefix) {
				msg = "admin token required: personal tokens can only manage their assigned products"
			}
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"ok": false, "error": gin.H{"code": "FORBIDDEN", "message": msg}})
			return
		}
		scopes := TokenScopes(cfg, token)
		primary := "upload"
		if len(scopes) == 2 {
			primary = "admin"
		}
		c.Set("token_scope", primary)
		c.Set("token_scopes", scopes)
		c.Next()
	}
}

// TokenScopes returns the scopes granted to token ("upload", "admin").
func TokenScopes(cfg *config.Config, token string) []string {
	if matchAnyToken(cfg.Auth.AdminTokens, token) {
		return adminScopes
	}
	if matchAnyToken(cfg.Auth.UploadTokens, token) {
		return uploadScopes
	}
	return nil
}

// PersonalTokenPrefix marks personal access tokens stored in the database.
const PersonalTokenPrefix = "ffp_"

// Principal is an authenticated caller: a configured admin token (full access),
// a configured upload token (upload only), or a personal access token that has
// full control of its assigned products.
type Principal struct {
	Admin, Upload bool
	TokenID, Name string
	Products      map[string]bool
}

// CanAccessProduct reports whether the caller may read or change productID.
func (p *Principal) CanAccessProduct(productID string) bool {
	return p.Admin || p.Products[productID]
}

// Scope is "admin", "member" (personal token), or "upload".
func (p *Principal) Scope() string {
	switch {
	case p.Admin:
		return "admin"
	case p.TokenID != "":
		return "member"
	default:
		return "upload"
	}
}

func (p *Principal) Scopes() []string {
	switch p.Scope() {
	case "admin":
		return adminScopes
	case "member":
		return []string{"upload", "member"}
	default:
		return uploadScopes
	}
}

// HashToken returns the hex SHA-256 digest stored for personal tokens.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Authenticate resolves token to a Principal, or returns nil for unknown tokens.
func Authenticate(cfg *config.Config, db *gorm.DB, token string) (*Principal, error) {
	switch {
	case token == "":
		return nil, nil
	case matchAnyToken(cfg.Auth.AdminTokens, token):
		return &Principal{Admin: true, Upload: true}, nil
	case matchAnyToken(cfg.Auth.UploadTokens, token):
		return &Principal{Upload: true}, nil
	case !strings.HasPrefix(token, PersonalTokenPrefix):
		return nil, nil
	}
	var t store.AccessToken
	if err := db.Where("token_hash = ?", HashToken(token)).First(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	if err := db.Model(&store.AccessTokenProduct{}).Where("token_id = ?", t.ID).Pluck("product_id", &ids).Error; err != nil {
		return nil, err
	}
	p := &Principal{TokenID: t.ID, Name: t.Name, Products: make(map[string]bool, len(ids))}
	for _, id := range ids {
		p.Products[id] = true
	}
	return p, nil
}

const principalKey = "principal"

// RequirePrincipal accepts configured admin tokens and personal tokens, plus
// configured upload tokens when allowUpload is set. Handlers must still check
// product access with PrincipalFrom(c).CanAccessProduct.
func RequirePrincipal(cfg *config.Config, db *gorm.DB, allowUpload bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader("X-Auth-Token")
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"ok": false, "error": gin.H{"code": "UNAUTHORIZED", "message": "missing token"}})
			return
		}
		p, err := Authenticate(cfg, db, token)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": "failed to verify token"}})
			return
		}
		if p == nil || (p.Scope() == "upload" && !allowUpload) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"ok": false, "error": gin.H{"code": "FORBIDDEN", "message": "invalid token"}})
			return
		}
		c.Set(principalKey, p)
		c.Set("token_scope", p.Scope())
		c.Set("token_scopes", p.Scopes())
		c.Next()
	}
}

// PrincipalFrom returns the caller set by RequirePrincipal. Every other
// authenticated route is guarded by RequireToken(cfg, "admin"), so a missing
// principal means full admin access.
func PrincipalFrom(c *gin.Context) *Principal {
	if v, ok := c.Get(principalKey); ok {
		return v.(*Principal)
	}
	return &Principal{Admin: true, Upload: true}
}

// allowedScope fails closed for any scope outside {"admin", "upload"}.
func allowedScope(cfg *config.Config, scope, token string) bool {
	if token == "" {
		return false
	}
	switch scope {
	case "admin":
		return matchAnyToken(cfg.Auth.AdminTokens, token)
	case "upload":
		return matchAnyToken(cfg.Auth.UploadTokens, token) || matchAnyToken(cfg.Auth.AdminTokens, token)
	default:
		return false
	}
}

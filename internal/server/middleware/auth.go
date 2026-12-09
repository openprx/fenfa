package middleware

import (
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/openprx/fenfa/internal/config"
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
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"ok": false, "error": gin.H{"code": "FORBIDDEN", "message": "invalid token"}})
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

package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/openprx/fenfa/internal/config"
)

// RequireToken checks X-Auth-Token header against config tokens by scope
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
		primaryScope := "upload"
		for _, s := range scopes {
			if s == "admin" {
				primaryScope = "admin"
				break
			}
		}
		c.Set("token_scope", primaryScope)
		c.Set("token_scopes", scopes)
		c.Next()
	}
}

// TokenScopes returns the scopes granted to token ("upload", "admin").
func TokenScopes(cfg *config.Config, token string) []string {
	if token == "" {
		return nil
	}
	isAdmin := false
	for _, t := range cfg.Auth.AdminTokens {
		if t == token {
			isAdmin = true
			break
		}
	}
	if isAdmin {
		return []string{"upload", "admin"}
	}
	for _, t := range cfg.Auth.UploadTokens {
		if t == token {
			return []string{"upload"}
		}
	}
	return nil
}

func allowedScope(cfg *config.Config, scope, token string) bool {
	if token == "" {
		return false
	}
	// Admin scope: only admin tokens
	if scope == "admin" {
		for _, t := range cfg.Auth.AdminTokens {
			if t == token {
				return true
			}
		}
		return false
	}
	// Other scopes (e.g., upload): allow either upload tokens or admin tokens
	for _, t := range cfg.Auth.UploadTokens {
		if t == token {
			return true
		}
	}
	for _, t := range cfg.Auth.AdminTokens {
		if t == token {
			return true
		}
	}
	return false
}

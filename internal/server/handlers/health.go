package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server/middleware"
)

func Healthz(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		sqlDB, err := db.DB()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": err.Error()}})
			return
		}
		if err := sqlDB.Ping(); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false, "error": gin.H{"code": "DB_DOWN", "message": err.Error()}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"status": "ok"}})
	}
}

// WhoAmI returns the authenticated token's permission scope.
func WhoAmI(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader("X-Auth-Token")
		scopes := middleware.TokenScopes(cfg, token)
		scope := "upload"
		for _, s := range scopes {
			if s == "admin" {
				scope = "admin"
				break
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"ok": true,
			"data": gin.H{
				"scope":  scope,
				"scopes": scopes,
			},
		})
	}
}


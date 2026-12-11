package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/lancache"
	"github.com/openprx/fenfa/internal/server/handlers"
	"github.com/openprx/fenfa/internal/server/middleware"
	"github.com/openprx/fenfa/internal/store"
	web "github.com/openprx/fenfa/internal/web"
)

func isAllowedUploadOrigin(origin string, db *gorm.DB, cfg *config.Config, reqHost string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	norm := strings.ToLower(u.Scheme + "://" + u.Host)
	if reqHost != "" && strings.EqualFold(u.Host, reqHost) {
		return true
	}
	candidates := []string{cfg.GetPrimaryDomain(), cfg.Server.DevProxyAdmin, cfg.Server.DevProxyFront}
	candidates = append(candidates, cfg.GetSecondaryDomains()...)
	var s store.SystemSettings
	if err := db.Where("id = ?", "default").First(&s).Error; err == nil {
		candidates = append(candidates, s.PrimaryDomain, s.UploadDomain)
		var sec []string
		if json.Unmarshal([]byte(s.SecondaryDomains), &sec) == nil {
			candidates = append(candidates, sec...)
		}
	}
	for _, raw := range candidates {
		if cu, err := url.Parse(strings.TrimSpace(raw)); err == nil && cu.Scheme != "" && cu.Host != "" {
			if strings.EqualFold(cu.Scheme+"://"+cu.Host, norm) {
				return true
			}
		}
	}
	return false
}

func spaOrProxy(proxyBase string, root fs.FS, keepPath bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if proxyBase != "" {
			target := proxyBase + "/"
			if keepPath {
				target = proxyBase + c.Request.URL.Path
				if q := c.Request.URL.RawQuery; q != "" {
					target += "?" + q
				}
			}
			c.Redirect(http.StatusTemporaryRedirect, target)
			return
		}
		serveSPA(root, c)
	}
}

func RegisterRoutes(g *gin.Engine, db *gorm.DB, cfg *config.Config) {
	g.GET("/healthz", handlers.Healthz(db))
	g.GET("/api/whoami", middleware.RequirePrincipal(cfg, db), handlers.WhoAmI())
	if cfg.Server.MCPEnabled {
		mcpHandler := gin.WrapH(mcpHTTPHandler(db, cfg))
		g.POST("/mcp", mcpHandler)
		g.GET("/mcp", mcpHandler)
		g.DELETE("/mcp", mcpHandler)
	}

	g.GET("/apps/:appID", handlers.LegacyAppRedirect(db))
	g.GET("/products/:productID", spaOrProxy(cfg.Server.DevProxyFront, web.Front(), true))
	g.GET("/api/apps/:appID", handlers.AppDetailJSON(db, cfg))
	g.GET("/api/products/:productID", handlers.ProductDetailJSON(db, cfg))
	g.GET("/api/products/slug/:slug", handlers.ProductDetailJSON(db, cfg))
	g.POST("/api/products/:productID/unlock", handlers.ProductUnlock(db, cfg))
	g.GET("/api/products/:productID/latest", handlers.ProductLatestRelease(db, cfg))
	g.GET("/icon/:appID", handlers.AppIcon(db))
	g.GET("/icon/products/:productID", handlers.ProductIcon(db))
	g.GET("/ios/:releaseID/manifest.plist", handlers.IOSManifest(db, cfg))
	g.GET("/d/:releaseID", handlers.Download(db, cfg))
	if cfg.Server.LANCache.Origin != "" {
		g.GET(lancache.FeedPath, handlers.LANCacheReleases(db, cfg))
	}
	g.POST("/events", handlers.PostEvent(db))
	g.GET("/udid/profile.mobileconfig", handlers.UDIDProfile(db, cfg))
	g.POST("/udid/callback", handlers.UDIDCallback(db, cfg))
	g.GET("/udid/status", handlers.UDIDStatus(db))

	upload := g.Group("/")
	upload.Use(func(c *gin.Context) {
		if origin := c.GetHeader("Origin"); origin != "" && isAllowedUploadOrigin(origin, db, cfg, c.Request.Host) {
			h := c.Writer.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Headers", "Content-Type, X-Auth-Token")
			h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})
	noContent := func(c *gin.Context) { c.Status(http.StatusNoContent) }
	upload.OPTIONS("/upload", noContent)
	upload.POST("/upload", middleware.RequirePrincipal(cfg, db), handlers.Upload(db, cfg))
	upload.OPTIONS("/smart-upload", noContent)
	upload.POST("/smart-upload", middleware.RequirePrincipal(cfg, db), handlers.SmartUpload(db, cfg))
	upload.OPTIONS("/admin/api/parse-app", noContent)
	upload.POST("/admin/api/parse-app", middleware.RequirePrincipal(cfg, db), handlers.ParseAppInfo())

	// Admin tokens and personal tokens; personal tokens only reach granted products.
	member := g.Group("/admin/api")
	member.Use(middleware.RequirePrincipal(cfg, db))
	owned := handlers.RequireProductAccess(db)
	member.GET("/variants", handlers.AdminListVariants(db))
	member.GET("/products", handlers.AdminListProducts(db))
	member.POST("/products", handlers.AdminCreateProduct(db))
	member.GET("/products/:productID", owned, handlers.AdminGetProduct(db))
	member.PUT("/products/:productID", owned, handlers.AdminUpdateProduct(db))
	member.DELETE("/products/:productID", owned, handlers.AdminDeleteProduct(db))
	member.GET("/products/:productID/webhook", owned, handlers.AdminGetProductWebhook(db))
	member.PUT("/products/:productID/webhook", owned, handlers.AdminPutProductWebhook(db))
	member.DELETE("/products/:productID/webhook", owned, handlers.AdminDeleteProductWebhook(db))
	member.POST("/products/:productID/webhook/test", owned, handlers.AdminTestProductWebhook(db, cfg))
	member.GET("/products/:productID/share-links", owned, handlers.AdminListShareLinks(db, cfg))
	member.POST("/products/:productID/share-links", owned, handlers.AdminCreateShareLink(db, cfg))
	member.DELETE("/products/:productID/share-links/:linkID", owned, handlers.AdminDeleteShareLink(db))
	member.POST("/products/:productID/variants", owned, handlers.AdminCreateVariant(db))
	member.GET("/variants/:variantID/stats", owned, handlers.AdminGetVariantStats(db))
	member.PUT("/variants/:variantID", owned, handlers.AdminUpdateVariant(db))
	member.DELETE("/variants/:variantID", owned, handlers.AdminDeleteVariant(db))
	member.PUT("/releases/:releaseID", owned, handlers.AdminUpdateRelease(db))
	member.DELETE("/releases/:releaseID", owned, handlers.AdminDeleteRelease(db))
	member.GET("/upload-config", handlers.GetUploadConfig(db))

	// Configured admin tokens only.
	admin := g.Group("/admin")
	admin.Use(middleware.RequireAdmin(cfg))
	admin.GET("/api/tokens", handlers.AdminListAccessTokens(db))
	admin.POST("/api/tokens", handlers.AdminCreateAccessToken(db, cfg))
	admin.PUT("/api/tokens/:tokenID", handlers.AdminUpdateAccessToken(db))
	admin.DELETE("/api/tokens/:tokenID", handlers.AdminDeleteAccessToken(db))
	admin.POST("/api/tokens/:tokenID/rotate", handlers.AdminRotateAccessToken(db, cfg))
	admin.GET("/api/tokens/:tokenID/secret", handlers.AdminGetAccessTokenSecret(db, cfg))
	admin.GET("/api/events", handlers.AdminListEvents(db))
	admin.GET("/api/ios_devices", handlers.AdminListIOSDevices(db))
	admin.PATCH("/api/ios_devices/:id", handlers.AdminRenameIOSDevice(db))
	admin.GET("/api/ios_variants", handlers.AdminListIOSVariants(db))
	admin.GET("/api/apps", handlers.AdminListApps(db))
	admin.GET("/api/apps/:appID", handlers.AdminGetApp(db))
	admin.PUT("/api/apps/:appID/publish", handlers.PublishApp(db))
	admin.PUT("/api/apps/:appID/unpublish", handlers.UnpublishApp(db))
	admin.GET("/api/settings", handlers.GetSystemSettings(db))
	admin.POST("/api/backup/run", handlers.AdminRunBackup(db))
	admin.PUT("/api/settings", handlers.UpdateSystemSettings(db))
	admin.GET("/api/apple/status", handlers.AppleStatus(db))
	admin.GET("/api/apple/devices", handlers.AppleListDevices(db))
	admin.POST("/api/devices/:id/register-apple", handlers.RegisterDeviceToApple(db, cfg))
	admin.POST("/api/devices/register-apple", handlers.BatchRegisterDevicesToApple(db, cfg))
	admin.GET("/api/variants/:variantID/signing", handlers.AdminGetVariantSigning(db))
	admin.PUT("/api/variants/:variantID/signing", handlers.AdminPutVariantSigning(db))
	admin.DELETE("/api/variants/:variantID/signing", handlers.AdminDeleteVariantSigning(db))
	admin.GET("/api/signing/secrets", handlers.AdminListSigningSecrets(db, cfg))
	admin.PUT("/api/signing/secrets", handlers.AdminPutSigningSecret(db, cfg))
	admin.DELETE("/api/signing/secrets", handlers.AdminDeleteSigningSecret(db))
	admin.POST("/api/signing/ios-certificate", handlers.AdminCreateIOSCertificate(db, cfg))
	admin.GET("/exports/releases.csv", handlers.ExportReleases(db))
	admin.GET("/exports/events.csv", handlers.ExportEvents(db))
	admin.GET("/exports/ios_devices.csv", handlers.ExportIOSDevices(db))

	g.GET("/", func(c *gin.Context) { c.Redirect(http.StatusFound, "/admin") })
	g.GET("/admin", spaOrProxy(cfg.Server.DevProxyAdmin, web.Admin(), false))
}

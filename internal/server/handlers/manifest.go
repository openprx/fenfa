package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

func isIOSManifestUA(ua string) bool {
	u := strings.ToLower(ua)
	for _, tok := range []string{"iphone", "ipad", "ipod", "darwin", "cfnetwork", "appstored"} {
		if strings.Contains(u, tok) {
			return true
		}
	}
	return false
}

func loadManifestMeta(db *gorm.DB, releaseID string) cachedManifest {
	cm, gen, ok := cacheGet[cachedManifest](db, "mmeta:"+releaseID)
	if ok {
		return cm
	}
	cm = computeManifestMeta(db, releaseID)
	if cm.status == http.StatusOK {
		cachePut(db, "mmeta:"+releaseID, gen, cm)
	}
	return cm
}

func computeManifestMeta(db *gorm.DB, releaseID string) cachedManifest {
	var rel store.Release
	if db.Where("id = ?", releaseID).First(&rel).Error != nil {
		return cachedManifest{status: http.StatusNotFound, errMsg: "not found"}
	}
	ctx, err := loadReleaseVariantContext(db, rel)
	if err != nil {
		var app store.App
		if rel.AppID == "" || db.Where("id = ?", rel.AppID).First(&app).Error != nil || !app.Published || legacyAppLocked(db, app.ID) {
			return cachedManifest{status: http.StatusNotFound, errMsg: "app not found"}
		}
		ctx = releaseVariantContext{Variant: store.Variant{Platform: app.Platform, Identifier: app.BundleID, Published: true}, Product: store.Product{Name: app.Name, Published: true}}
	}
	if !ctx.Product.Published || (!ctx.Variant.Published && ctx.Variant.ID != "") {
		return cachedManifest{status: http.StatusNotFound, errMsg: "variant not published"}
	}
	if !strings.EqualFold(ctx.Variant.Platform, "ios") {
		return cachedManifest{status: http.StatusNotFound, errMsg: "not an ios release"}
	}
	ver := rel.Version
	if rel.Build > 0 && ver != "" {
		ver = fmt.Sprintf("%s (%d)", rel.Version, rel.Build)
	}
	bundleID := ctx.Variant.Identifier
	if bundleID == "" {
		var pp store.ProvisioningProfile
		if db.Select("bundle_id").Where("release_id = ?", rel.ID).First(&pp).Error == nil {
			bundleID = pp.BundleID
		}
	}
	return cachedManifest{status: http.StatusOK, relID: rel.ID, bundleID: bundleID, version: ver, title: ctx.Product.Name,
		productID: ctx.Product.ID, locked: !isPublicProduct(ctx.Product)}
}

func IOSManifest(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		cm := loadManifestMeta(db, c.Param("releaseID"))
		if cm.status != http.StatusOK {
			c.String(cm.status, cm.errMsg)
			return
		}
		if !isIOSManifestUA(c.Request.UserAgent()) {
			c.String(http.StatusForbidden, "This app is only available on iOS devices")
			return
		}
		dl := resolvePublicDomains(c, db, cfg).DownloadBase + "/d/" + cm.relID
		lan := c.Query("lan")
		if cfg.Server.LANCache.Origin != "" && len(lan) > 0 && len(lan) <= 96 && lan != "probe" {
			dl += "?lan=" + url.QueryEscape(lan)
			c.Header("Cache-Control", "private, no-store")
		}
		if cm.locked {
			// iOS fetches the IPA without cookies: sign its URL for this visitor.
			var p store.Product
			if err := db.Where("id = ?", cm.productID).First(&p).Error; err != nil {
				c.String(http.StatusNotFound, "not found")
				return
			}
			allowed, grant, err := productAccess(c, db, p)
			if err != nil {
				c.String(http.StatusInternalServerError, "could not check access")
				return
			}
			if !allowed {
				c.String(http.StatusForbidden, "Open the install page to install this app")
				return
			}
			a, err := fileGrantParam(db, grant)
			if err != nil {
				c.String(http.StatusInternalServerError, "could not sign the download")
				return
			}
			c.Header("Cache-Control", "no-store")
			c.Data(http.StatusOK, "application/xml", []byte(plistTemplate(withGrantParam(dl, a), cm.bundleID, cm.version, cm.title)))
			return
		}
		if strings.Contains(dl, "?") {
			c.Data(http.StatusOK, "application/xml", []byte(plistTemplate(dl, cm.bundleID, cm.version, cm.title)))
			return
		}
		xKey := "mxml:" + cm.relID + "\x00" + dl
		xmlBytes, gen, ok := cacheGet[[]byte](db, xKey)
		if ok {
			c.Data(http.StatusOK, "application/xml", xmlBytes)
			return
		}
		xmlBytes = []byte(plistTemplate(dl, cm.bundleID, cm.version, cm.title))
		cachePut(db, xKey, gen, xmlBytes)
		c.Data(http.StatusOK, "application/xml", xmlBytes)
	}
}

func plistTemplate(downloadURL, bundleID, version, title string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>items</key><array><dict><key>assets</key><array><dict><key>kind</key><string>software-package</string><key>url</key><string>%s</string></dict></array><key>metadata</key><dict><key>bundle-identifier</key><string>%s</string><key>bundle-version</key><string>%s</string><key>kind</key><string>software</string><key>title</key><string>%s</string></dict></dict></array></dict></plist>`,
		xmlEscapeText(downloadURL), xmlEscapeText(bundleID), xmlEscapeText(version), xmlEscapeText(title))
}

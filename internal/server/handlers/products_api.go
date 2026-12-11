package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

type publicDomains struct {
	Primary      string
	DownloadBase string
}

type releaseActionLinks struct {
	Download    string `json:"download"`
	ReleasePage string `json:"release_page"`
	IOSManifest string `json:"ios_manifest,omitempty"`
	IOSInstall  string `json:"ios_install,omitempty"`
}

func loadProductTree(db *gorm.DB, productID string, onlyPublished bool) ([]store.Variant, map[string][]store.Release, map[string]store.ProvisioningProfile, error) {
	q := db.Where("product_id = ?", productID)
	if onlyPublished {
		q = q.Where("published = ?", true)
	}
	var variants []store.Variant
	if err := q.Order("sort_order asc, created_at asc").Find(&variants).Error; err != nil {
		return nil, nil, nil, err
	}
	byVariant := make(map[string][]store.Release, len(variants))
	if len(variants) == 0 {
		return variants, byVariant, map[string]store.ProvisioningProfile{}, nil
	}
	vids := make([]string, len(variants))
	for i, v := range variants {
		vids[i] = v.ID
	}
	var releases []store.Release
	if err := db.Where("variant_id IN ?", vids).Order("build desc, created_at desc").Find(&releases).Error; err != nil {
		return nil, nil, nil, err
	}
	rids := make([]string, len(releases))
	for i, r := range releases {
		byVariant[r.VariantID] = append(byVariant[r.VariantID], r)
		rids[i] = r.ID
	}
	return variants, byVariant, loadProfilesByIDs(db, rids), nil
}

func ProductDetailJSON(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := coalesceFirstNonEmpty(c.Param("productID"), c.Param("slug"))
		domains := resolvePublicDomains(c, db, cfg)
		cacheKey := "prod:" + key + "\x00" + domains.Primary + "\x00" + domains.DownloadBase
		cached, gen, ok := cacheGet[[]byte](db, cacheKey)
		if ok {
			c.Data(http.StatusOK, "application/json; charset=utf-8", cached)
			return
		}

		product, err := findProductForKey(db, key)
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		if !product.Published {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not published")
			return
		}
		allowed, grant, err := productAccess(c, db, product)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "failed to check access")
			return
		}
		if !allowed {
			writeAccessRequired(c, product, productIconURL(product, domains.Primary))
			return
		}
		grantParam, err := fileGrantParam(db, grant)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "failed to sign links")
			return
		}

		variants, releaseMap, profileMap, err := loadProductTree(db, product.ID, true)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "failed to load product variants")
			return
		}
		productKey := productPathKey(product)
		items := make([]gin.H, 0, len(variants))
		for _, v := range variants {
			rels := releaseMap[v.ID]
			relPayloads := make([]gin.H, 0, len(rels))
			var latest gin.H
			for _, r := range rels {
				rd := gin.H{
					"id": r.ID, "version": r.Version, "build": r.Build, "created_at": r.CreatedAt,
					"download_count": r.DownloadCount, "size_bytes": r.SizeBytes, "channel": r.Channel,
					"min_os": r.MinOS, "changelog": r.Changelog, "notarized": r.Notarized,
					"actions": releaseActions(productKey, v.Platform, domains, r.ID, grantParam),
				}
				if cfg.Server.LANCache.Origin != "" && strings.HasPrefix(r.StoragePath, "s3://") {
					rd["lan_cache"] = true
				}
				if p, ok := profileMap[r.ID]; ok {
					rd["provisioning_profile"] = formatProvisioningProfile(p)
				}
				relPayloads = append(relPayloads, rd)
				if latest == nil {
					latest = rd
				}
			}
			items = append(items, gin.H{
				"id": v.ID, "platform": v.Platform, "identifier": v.Identifier, "legacy_app_id": v.LegacyAppID,
				"display_name": v.DisplayName, "arch": v.Arch, "installer_type": v.InstallerType,
				"min_os": v.MinOS, "published": v.Published, "latest_release": latest, "releases": relPayloads,
			})
		}

		body, err := json.Marshal(gin.H{"ok": true, "data": gin.H{
			"product":  gin.H{"id": product.ID, "slug": product.Slug, "name": product.Name, "description": product.Description, "icon_url": productIconURL(product, domains.Primary), "published": product.Published},
			"variants": items,
		}})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "ENCODE", err.Error())
			return
		}
		// Links in a non-public product's payload are signed for this visitor.
		if grant == nil {
			cachePut(db, cacheKey, gen, body)
		} else {
			c.Header("Cache-Control", "no-store")
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
	}
}

// ProductLatestRelease answers in-app update checks with a platform's newest
// release, ordered like the install page: highest build, then newest upload.
// Non-public products omit download_url; clients open the gated page_url.
func ProductLatestRelease(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		platform := strings.ToLower(strings.TrimSpace(c.Query("platform")))
		if !isValidPlatform(platform) {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "platform must be ios, android, macos, windows, or linux")
			return
		}
		var current int64
		hasBuild := c.Query("build") != ""
		if hasBuild {
			n, err := strconv.ParseInt(c.Query("build"), 10, 64)
			if err != nil {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "build must be an integer")
				return
			}
			current = n
		}
		p, err := findProductForKey(db, c.Param("productID"))
		if err != nil || !p.Published {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		q := db.Model(&store.Release{}).Select("releases.*").Joins("JOIN variants ON variants.id = releases.variant_id").
			Where("variants.product_id = ? AND variants.published AND variants.platform = ?", p.ID, platform)
		if arch := c.Query("arch"); arch != "" {
			q = q.Where("variants.arch = ?", arch)
		}
		if channel := c.Query("channel"); channel != "" {
			q = q.Where("releases.channel = ?", channel)
		}
		var r store.Release
		if err := q.Order("releases.build desc, releases.created_at desc").Limit(1).Find(&r).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "failed to load releases")
			return
		}
		if r.ID == "" {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "no matching release")
			return
		}
		var v store.Variant
		if err := db.Select("id, arch").Where("id = ?", r.VariantID).First(&v).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "failed to load variant")
			return
		}
		d := resolvePublicDomains(c, db, cfg)
		data := gin.H{
			"product": gin.H{"id": p.ID, "slug": p.Slug, "name": p.Name}, "platform": platform, "arch": v.Arch,
			"version": r.Version, "build": r.Build, "channel": r.Channel, "changelog": r.Changelog, "min_os": r.MinOS,
			"size_bytes": r.SizeBytes, "sha256": r.SHA256, "created_at": r.CreatedAt,
			"page_url": d.Primary + "/products/" + productPathKey(p) + "?r=" + r.ID,
		}
		if isPublicProduct(p) {
			data["download_url"] = d.DownloadBase + "/d/" + r.ID
		}
		if hasBuild {
			data["update_available"] = r.Build > current
		}
		c.Header("Cache-Control", "no-store")
		okJSON(c, http.StatusOK, data)
	}
}

func findProductForKey(db *gorm.DB, key string) (store.Product, error) {
	if key == "" {
		return store.Product{}, gorm.ErrRecordNotFound
	}
	var p store.Product
	if db.Where("id = ? OR slug = ?", key, key).First(&p).Error != nil {
		return store.Product{}, gorm.ErrRecordNotFound
	}
	return p, nil
}

// releaseActions builds a release's links. A non-empty grant is appended to
// the download and manifest URLs, which iOS fetches without cookies.
func releaseActions(productKey, platform string, domains publicDomains, releaseID, grant string) releaseActionLinks {
	a := releaseActionLinks{Download: withGrantParam(domains.DownloadBase+"/d/"+releaseID, grant), ReleasePage: domains.Primary + "/products/" + productKey + "?r=" + releaseID}
	if strings.EqualFold(platform, "ios") {
		a.IOSManifest = withGrantParam(domains.Primary+"/ios/"+releaseID+"/manifest.plist", grant)
		a.IOSInstall = "itms-services://?action=download-manifest&url=" + url.QueryEscape(a.IOSManifest)
	}
	return a
}

const defaultPrimaryDomain = "http://localhost:8000"

func isSafeHost(host string) bool {
	if host == "" {
		return false
	}
	for i := 0; i < len(host); i++ {
		if ch := host[i]; ch <= 0x20 || ch == '/' || ch == '\\' || ch == '@' || ch == '?' || ch == '#' {
			return false
		}
	}
	return true
}

func requestScheme(req *http.Request) string {
	if req == nil {
		return "http"
	}
	if p := strings.ToLower(strings.TrimSpace(req.Header.Get("X-Forwarded-Proto"))); p == "https" || p == "http" {
		return p
	}
	if req.TLS != nil {
		return "https"
	}
	return "http"
}

func resolvePublicDomains(c *gin.Context, db *gorm.DB, cfg *config.Config) publicDomains {
	return publicDomainsForRequest(db, cfg, c.Request)
}

func publicDomainsForRequest(db *gorm.DB, cfg *config.Config, req *http.Request) publicDomains {
	scheme, reqHost := requestScheme(req), ""
	if req != nil {
		reqHost = req.Host
	}
	dKey := "dom:" + cfg.GetPrimaryDomain() + "\x00" + scheme + "\x00" + reqHost
	d, gen, ok := cacheGet[publicDomains](db, dKey)
	if ok {
		return d
	}
	primary, secondary := cfg.GetPrimaryDomain(), []string(nil)
	if s, ok := getCachedSettings(db); ok {
		if s.PrimaryDomain != "" && s.PrimaryDomain != defaultPrimaryDomain {
			primary = s.PrimaryDomain
		}
		if s.SecondaryDomains != "" && s.SecondaryDomains != "[]" {
			_ = json.Unmarshal([]byte(s.SecondaryDomains), &secondary)
		}
	}
	if len(secondary) == 0 {
		secondary = cfg.Server.SecondaryDomains
	}
	normalize := func(raw string) string {
		r := strings.TrimRight(strings.TrimSpace(raw), "/")
		if !strings.HasPrefix(r, "http://") && !strings.HasPrefix(r, "https://") {
			r = scheme + "://" + r
		}
		if req != nil {
			if u, err := url.Parse(r); err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") {
				if isSafeHost(reqHost) {
					return scheme + "://" + reqHost
				}
				return r
			}
			if scheme == "https" && strings.HasPrefix(r, "http://") {
				return "https://" + strings.TrimPrefix(r, "http://")
			}
		}
		return r
	}
	d = publicDomains{Primary: normalize(primary)}
	d.DownloadBase = d.Primary
	if len(secondary) > 0 && secondary[0] != "" {
		d.DownloadBase = normalize(secondary[0])
	}
	cachePut(db, dKey, gen, d)
	return d
}

func productPathKey(p store.Product) string { return coalesceFirstNonEmpty(p.Slug, p.ID) }

func productIconURL(p store.Product, primary string) string {
	if p.IconPath != "" {
		return primary + "/icon/products/" + p.ID
	}
	if p.LegacyAppID != nil && *p.LegacyAppID != "" {
		return primary + "/icon/" + *p.LegacyAppID
	}
	return ""
}

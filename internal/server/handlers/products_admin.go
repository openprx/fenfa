package handlers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	s3client "github.com/openprx/fenfa/internal/s3"
	"github.com/openprx/fenfa/internal/store"
)

var productWriteMu sync.Mutex

type adminVariantInput struct {
	Platform      string `json:"platform"`
	Identifier    string `json:"identifier"`
	DisplayName   string `json:"display_name"`
	Arch          string `json:"arch"`
	InstallerType string `json:"installer_type"`
	MinOS         string `json:"min_os"`
	Published     *bool  `json:"published"`
	SortOrder     *int   `json:"sort_order"`
}

type adminProductInput struct {
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	Description *string `json:"description"`
	Published   *bool   `json:"published"`
}

func isValidPlatform(p string) bool {
	_, ok := allowedPlatformExts[strings.ToLower(strings.TrimSpace(p))]
	return ok
}

func createAdminProduct(db *gorm.DB, input adminProductInput, published bool) (store.Product, error) {
	productWriteMu.Lock()
	defer productWriteMu.Unlock()
	slug := coalesceFirstNonEmpty(adminSlugify(input.Slug), adminSlugify(input.Name), "product")
	desc := ""
	if input.Description != nil {
		desc = *input.Description
	}
	p := store.Product{ID: "prd_" + randHexN(8), Name: strings.TrimSpace(input.Name), Slug: slug, Description: desc, Published: published}
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		if p.Slug, err = nextAdminProductSlug(tx, slug); err != nil {
			return err
		}
		if err = tx.Select("*").Create(&p).Error; err != nil {
			return err
		}
		if p.Published != published {
			p.Published = published
			return tx.Model(&p).Update("published", published).Error
		}
		return nil
	})
	return p, err
}

func adminProductPayload(p store.Product) gin.H {
	return gin.H{
		"id": p.ID, "slug": p.Slug, "name": p.Name, "description": p.Description,
		"icon_url": productIconURL(p, ""), "published": p.Published, "created_at": p.CreatedAt, "updated_at": p.UpdatedAt,
	}
}

func createAdminVariant(db *gorm.DB, p store.Product, input adminVariantInput, published bool) (store.Variant, error) {
	v := store.Variant{
		ID: "var_" + randHexN(8), ProductID: p.ID, Platform: strings.ToLower(strings.TrimSpace(input.Platform)),
		Identifier: input.Identifier, DisplayName: coalesceFirstNonEmpty(input.DisplayName, p.Name),
		Arch: input.Arch, InstallerType: input.InstallerType, MinOS: input.MinOS, Published: published,
	}
	if input.SortOrder != nil {
		v.SortOrder = *input.SortOrder
	}
	if err := db.Select("*").Create(&v).Error; err != nil {
		return store.Variant{}, err
	}
	if v.Published != published {
		if err := db.Model(&v).Update("published", published).Error; err != nil {
			return store.Variant{}, err
		}
		v.Published = published
	}
	return v, nil
}

func adminVariantPayload(v store.Variant) gin.H {
	return gin.H{
		"id": v.ID, "product_id": v.ProductID, "platform": v.Platform, "identifier": v.Identifier,
		"legacy_app_id": v.LegacyAppID, "display_name": v.DisplayName, "arch": v.Arch,
		"installer_type": v.InstallerType, "min_os": v.MinOS, "published": v.Published, "sort_order": v.SortOrder,
	}
}

func findAdminProduct(db *gorm.DB, idOrSlug string) (store.Product, error) {
	var p store.Product
	key := strings.TrimSpace(idOrSlug)
	return p, db.Where("id = ? OR slug = ?", key, key).First(&p).Error
}

func AdminListProducts(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		cacheKey := "aprod:" + c.Request.URL.RawQuery
		cached, gen, ok := cacheGet[[]byte](db, cacheKey)
		if ok {
			c.Data(http.StatusOK, "application/json; charset=utf-8", cached)
			return
		}
		dbFail := func() { errJSON(c, http.StatusInternalServerError, "DB", "failed to list products") }

		q := db.Model(&store.Product{})
		if s := c.Query("q"); s != "" {
			like := "%" + s + "%"
			q = q.Where("name LIKE ? OR slug LIKE ?", like, like)
		}
		if pub := c.Query("published"); pub == "true" || pub == "false" {
			q = q.Where("published = ?", pub == "true")
		}
		var total int64
		limit, offset := parseLimitOffset(c, 200, 1000)

		var products []store.Product
		if q.Count(&total).Error != nil || q.Order("created_at desc").Limit(limit).Offset(offset).Find(&products).Error != nil {
			dbFail()
			return
		}

		productIDs := make([]string, len(products))
		for i, p := range products {
			productIDs[i] = p.ID
		}
		variantsByProd := make(map[string][]store.Variant, len(products))
		var allVariantIDs []string
		variantToProd := make(map[string]string)
		if len(productIDs) > 0 {
			var allVariants []store.Variant
			if db.Where("product_id IN ?", productIDs).Order("sort_order asc, created_at asc").Find(&allVariants).Error != nil {
				dbFail()
				return
			}
			for _, v := range allVariants {
				variantsByProd[v.ProductID] = append(variantsByProd[v.ProductID], v)
				allVariantIDs = append(allVariantIDs, v.ID)
				variantToProd[v.ID] = v.ProductID
			}
		}

		downloadsByProd := make(map[string]int64, len(products))
		latestByProd := make(map[string]store.Release, len(products))
		if len(allVariantIDs) > 0 {
			var rels []store.Release
			if db.Select("id, variant_id, version, build, download_count, created_at").
				Where("variant_id IN ?", allVariantIDs).Order("build desc, created_at desc").Find(&rels).Error != nil {
				dbFail()
				return
			}
			for _, r := range rels {
				pid := variantToProd[r.VariantID]
				downloadsByProd[pid] += r.DownloadCount
				if _, exists := latestByProd[pid]; !exists {
					latestByProd[pid] = r
				}
			}
		}

		items := make([]gin.H, 0, len(products))
		for _, p := range products {
			vs := variantsByProd[p.ID]
			platforms, seen := make([]string, 0, len(vs)), make(map[string]bool, len(vs))
			for _, v := range vs {
				if !seen[v.Platform] {
					seen[v.Platform] = true
					platforms = append(platforms, v.Platform)
				}
			}
			item := adminProductPayload(p)
			item["variant_count"], item["platforms"], item["downloads"] = len(vs), platforms, downloadsByProd[p.ID]
			if lat, ok := latestByProd[p.ID]; ok {
				item["latest_version"], item["latest_build"], item["latest_release_at"] = lat.Version, lat.Build, lat.CreatedAt
			}
			items = append(items, item)
		}

		body, err := json.Marshal(gin.H{"ok": true, "data": gin.H{"items": items, "total": total}})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "ENCODE", err.Error())
			return
		}
		cachePut(db, cacheKey, gen, body)
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
	}
}

func adminReleaseItem(r store.Release) gin.H {
	return gin.H{
		"id": r.ID, "version": r.Version, "build": r.Build, "created_at": r.CreatedAt,
		"download_count": r.DownloadCount, "size_bytes": r.SizeBytes, "channel": r.Channel,
		"min_os": r.MinOS, "changelog": r.Changelog, "file_ext": r.FileExt, "file_name": r.FileName,
	}
}

func AdminGetProduct(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		variants, releaseMap, profileMap, err := loadProductTree(db, p.ID, false)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		items := make([]gin.H, 0, len(variants))
		for _, v := range variants {
			rels := make([]gin.H, 0, len(releaseMap[v.ID]))
			for _, r := range releaseMap[v.ID] {
				item := adminReleaseItem(r)
				if pr, ok := profileMap[r.ID]; ok {
					item["provisioning_profile"] = formatProvisioningProfile(pr)
				}
				rels = append(rels, item)
			}
			vp := adminVariantPayload(v)
			delete(vp, "product_id")
			vp["releases"] = rels
			items = append(items, vp)
		}
		okJSON(c, http.StatusOK, gin.H{"product": adminProductPayload(p), "variants": items})
	}
}

func AdminGetVariantStats(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var v store.Variant
		if db.Where("id = ?", c.Param("variantID")).First(&v).Error != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not found")
			return
		}
		var p store.Product
		if db.Where("id = ?", v.ProductID).First(&p).Error != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var releases []store.Release
		db.Where("variant_id = ?", v.ID).Order("build desc, created_at desc").Find(&releases)
		items := make([]gin.H, 0, len(releases))
		for _, r := range releases {
			item := adminReleaseItem(r)
			delete(item, "size_bytes")
			items = append(items, item)
		}
		vp := adminVariantPayload(v)
		delete(vp, "legacy_app_id")
		delete(vp, "sort_order")
		okJSON(c, http.StatusOK, gin.H{"product": gin.H{"id": p.ID, "slug": p.Slug, "name": p.Name}, "variant": vp, "releases": items})
	}
}

func AdminCreateProduct(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminProductInput
		if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Name) == "" {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid product payload")
			return
		}
		p, err := createAdminProduct(db, input, input.Published == nil || *input.Published)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusCreated, gin.H{"product": adminProductPayload(p)})
	}
}

func updateAdminProduct(db *gorm.DB, p *store.Product, updates map[string]any) error {
	if len(updates) > 0 {
		if err := db.Model(p).Updates(updates).Error; err != nil {
			return err
		}
	}
	return db.First(p, "id = ?", p.ID).Error
}

func AdminUpdateProduct(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminProductInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid product payload")
			return
		}
		productWriteMu.Lock()
		defer productWriteMu.Unlock()
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		updates := map[string]any{}
		if name := strings.TrimSpace(input.Name); name != "" {
			updates["name"] = name
		}
		if input.Description != nil {
			updates["description"] = *input.Description
		}
		if input.Published != nil {
			updates["published"] = *input.Published
		}
		if input.Slug != "" {
			slug := adminSlugify(input.Slug)
			if slug == "" {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid slug")
				return
			}
			var existing store.Product
			if slug != p.Slug && db.Where("slug = ? AND id <> ?", slug, p.ID).First(&existing).Error == nil {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "slug already exists")
				return
			}
			updates["slug"] = slug
		}
		if err := updateAdminProduct(db, &p, updates); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"product": adminProductPayload(p)})
	}
}

func AdminCreateVariant(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminVariantInput
		if err := c.ShouldBindJSON(&input); err != nil || !isValidPlatform(input.Platform) {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid variant payload")
			return
		}
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var v store.Variant
		err = db.Transaction(func(tx *gorm.DB) error {
			var e error
			v, e = createAdminVariant(tx, p, input, input.Published == nil || *input.Published)
			return e
		})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusCreated, gin.H{"variant": adminVariantPayload(v)})
	}
}

func AdminUpdateVariant(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminVariantInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid variant payload")
			return
		}
		if input.Platform != "" && !isValidPlatform(input.Platform) {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid platform")
			return
		}
		var v store.Variant
		if db.Where("id = ?", c.Param("variantID")).First(&v).Error != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not found")
			return
		}
		updates := map[string]any{}
		for k, val := range map[string]string{
			"platform": strings.ToLower(strings.TrimSpace(input.Platform)), "identifier": input.Identifier,
			"display_name": input.DisplayName, "arch": input.Arch, "installer_type": input.InstallerType, "min_os": input.MinOS,
		} {
			if val != "" {
				updates[k] = val
			}
		}
		if input.Published != nil {
			updates["published"] = *input.Published
		}
		if input.SortOrder != nil {
			updates["sort_order"] = *input.SortOrder
		}
		if len(updates) > 0 {
			if err := db.Model(&v).Updates(updates).Error; err != nil {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
				return
			}
		}
		if err := db.Where("id = ?", v.ID).First(&v).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"variant": adminVariantPayload(v)})
	}
}

func adminSlugify(input string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(strings.ToLower(input)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
		} else if (r == '-' || r == '_' || unicode.IsSpace(r)) && !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func nextAdminProductSlug(db *gorm.DB, base string) (string, error) {
	var existing []string
	if err := db.Model(&store.Product{}).Where("slug = ? OR slug LIKE ?", base, base+"-%").Pluck("slug", &existing).Error; err != nil {
		return "", err
	}
	used := make(map[string]struct{}, len(existing))
	for _, s := range existing {
		used[s] = struct{}{}
	}
	if _, ok := used[base]; !ok {
		return base, nil
	}
	for i := 2; ; i++ {
		if cand := base + "-" + strconv.Itoa(i); !func() bool { _, ok := used[cand]; return ok }() {
			return cand, nil
		}
	}
}

func deleteReleaseFiles(db *gorm.DB, releases []store.Release) {
	var s3c *s3client.Client
	if s, ok := getCachedSettings(db); ok && s.S3Endpoint != "" && s.S3Bucket != "" && s.S3AccessKey != "" && s.S3SecretKey != "" {
		s3c = s3client.NewClient(s.S3Endpoint, s.S3Bucket, s.S3AccessKey, s.S3SecretKey)
	}
	for _, r := range releases {
		if r.StoragePath == "" {
			continue
		}
		if strings.HasPrefix(r.StoragePath, "s3://") {
			if s3c != nil {
				if err := s3c.Delete(context.Background(), strings.TrimPrefix(r.StoragePath, "s3://")); err != nil {
					log.Printf("WARN: failed to delete s3 object %s: %v", r.StoragePath, err)
				}
			}
			continue
		}
		if err := os.Remove(r.StoragePath); err != nil && !os.IsNotExist(err) {
			log.Printf("WARN: failed to delete file %s: %v", r.StoragePath, err)
		}
		if dir := filepath.Dir(r.StoragePath); strings.HasPrefix(filepath.ToSlash(filepath.Clean(dir)), "uploads/") {
			_ = os.Remove(filepath.Join(dir, "meta.json"))
			_ = os.Remove(dir)
		}
	}
}

func deleteVariantsCascadeTx(tx *gorm.DB, vids []string) ([]store.Release, error) {
	if len(vids) == 0 {
		return nil, nil
	}
	var releases []store.Release
	if err := tx.Where("variant_id IN ?", vids).Find(&releases).Error; err != nil {
		return nil, err
	}
	if len(releases) > 0 {
		rids := make([]string, len(releases))
		for i, r := range releases {
			rids[i] = r.ID
		}
		if err := tx.Where("release_id IN ?", rids).Delete(&store.ProvisioningProfile{}).Error; err != nil {
			return nil, err
		}
	}
	for _, m := range []any{&store.DeviceAppBinding{}, &store.UDIDNonce{}, &store.Release{}} {
		if err := tx.Where("variant_id IN ?", vids).Delete(m).Error; err != nil {
			return nil, err
		}
	}
	return releases, nil
}

func AdminDeleteProduct(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var releases []store.Release
		if err := db.Transaction(func(tx *gorm.DB) error {
			var vids []string
			if err := tx.Model(&store.Variant{}).Where("product_id = ?", p.ID).Pluck("id", &vids).Error; err != nil {
				return err
			}
			if releases, err = deleteVariantsCascadeTx(tx, vids); err != nil {
				return err
			}
			if err := tx.Where("product_id = ?", p.ID).Delete(&store.Variant{}).Error; err != nil {
				return err
			}
			return tx.Delete(&p).Error
		}); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		deleteReleaseFiles(db, releases)
		if p.IconPath != "" {
			_ = os.Remove(p.IconPath)
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

func AdminDeleteVariant(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var v store.Variant
		if db.Where("id = ?", c.Param("variantID")).First(&v).Error != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not found")
			return
		}
		var releases []store.Release
		if err := db.Transaction(func(tx *gorm.DB) error {
			var e error
			if releases, e = deleteVariantsCascadeTx(tx, []string{v.ID}); e != nil {
				return e
			}
			return tx.Delete(&v).Error
		}); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		deleteReleaseFiles(db, releases)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

func AdminDeleteRelease(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var r store.Release
		if db.Where("id = ?", c.Param("releaseID")).First(&r).Error != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "release not found")
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("release_id = ?", r.ID).Delete(&store.ProvisioningProfile{}).Error; err != nil {
				return err
			}
			return tx.Delete(&r).Error
		}); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		deleteReleaseFiles(db, []store.Release{r})
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

type adminReleaseUpdateInput struct {
	Changelog *string `json:"changelog"`
	Channel   *string `json:"channel"`
	MinOS     *string `json:"min_os"`
}

// validReleaseLabel reports whether v is at most 64 runes with no ASCII control characters.
func validReleaseLabel(v string) bool {
	if utf8.RuneCountInString(v) > 64 {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// AdminUpdateRelease partially updates release metadata: omitted fields are kept, "" clears a field.
func AdminUpdateRelease(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminReleaseUpdateInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid release payload")
			return
		}
		updates := map[string]any{}
		if input.Changelog != nil {
			updates["changelog"] = *input.Changelog
		}
		for col, v := range map[string]*string{"channel": input.Channel, "min_os": input.MinOS} {
			if v == nil {
				continue
			}
			if !validReleaseLabel(*v) {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "channel and min_os must be at most 64 characters without control characters")
				return
			}
			updates[col] = *v
		}
		if len(updates) == 0 {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "specify at least one of changelog, channel, min_os")
			return
		}
		var r store.Release
		if err := db.Where("id = ?", c.Param("releaseID")).First(&r).Error; err != nil {
			if isMissingRecord(err) {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "release not found")
			} else {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			}
			return
		}
		if err := db.Model(&r).Updates(updates).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		if err := db.Where("id = ?", r.ID).First(&r).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		item := adminReleaseItem(r)
		item["variant_id"] = r.VariantID
		okJSON(c, http.StatusOK, gin.H{"release": item})
	}
}

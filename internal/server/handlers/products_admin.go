package handlers

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/openprx/fenfa/internal/server/middleware"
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
	AccessMode  *string `json:"access_mode"`
	Password    *string `json:"password"`
	// RetainReleases keeps the newest N releases per variant; 0 keeps all.
	RetainReleases *int `json:"retain_releases"`
}

func isValidPlatform(p string) bool {
	_, ok := allowedPlatformExts[strings.ToLower(strings.TrimSpace(p))]
	return ok
}

// createAdminProduct creates a product. A non-empty ownerTokenID grants that
// personal access token control of the new product in the same transaction.
func createAdminProduct(db *gorm.DB, input adminProductInput, published bool, ownerTokenID string) (store.Product, error) {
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
		if ownerTokenID != "" {
			if err = tx.Create(&store.AccessTokenProduct{TokenID: ownerTokenID, ProductID: p.ID}).Error; err != nil {
				return err
			}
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
		"icon_url": productIconURL(p, ""), "published": p.Published, "retain_releases": p.RetainReleases,
		"created_at": p.CreatedAt, "updated_at": p.UpdatedAt,
		"access_mode": productAccessMode(p), "password_set": p.PasswordHash != "",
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

// productScope limits queries to the products a personal token may access.
// Admin callers are not limited.
func productScope(q *gorm.DB, col string, p *middleware.Principal) *gorm.DB {
	if p.Admin {
		return q
	}
	ids := make([]string, 0, len(p.Products))
	for id := range p.Products {
		ids = append(ids, id)
	}
	return q.Where(col+" IN ?", ids)
}

type productListFilter struct {
	Query, Published string
	Limit, Offset    int
}

// listAdminProducts returns product summaries with variant counts, platforms,
// downloads, and the latest release, limited to what the principal may access.
func listAdminProducts(db *gorm.DB, principal *middleware.Principal, f productListFilter) ([]gin.H, int64, error) {
	q := productScope(db.Model(&store.Product{}), "id", principal)
	if f.Query != "" {
		like := "%" + f.Query + "%"
		q = q.Where("name LIKE ? OR slug LIKE ?", like, like)
	}
	if f.Published == "true" || f.Published == "false" {
		q = q.Where("published = ?", f.Published == "true")
	}
	var total int64
	var products []store.Product
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := q.Order("created_at desc").Limit(f.Limit).Offset(f.Offset).Find(&products).Error; err != nil {
		return nil, 0, err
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
		if err := db.Where("product_id IN ?", productIDs).Order("sort_order asc, created_at asc").Find(&allVariants).Error; err != nil {
			return nil, 0, err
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
		if err := db.Select("id, variant_id, version, build, download_count, created_at").
			Where("variant_id IN ?", allVariantIDs).Order("build desc, created_at desc").Find(&rels).Error; err != nil {
			return nil, 0, err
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
	return items, total, nil
}

func AdminListProducts(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := middleware.PrincipalFrom(c)
		cacheKey := "aprod:" + principal.TokenID + "?" + c.Request.URL.RawQuery
		cached, gen, ok := cacheGet[[]byte](db, cacheKey)
		if ok {
			c.Data(http.StatusOK, "application/json; charset=utf-8", cached)
			return
		}
		limit, offset := parseLimitOffset(c, 200, 1000)
		items, total, err := listAdminProducts(db, principal, productListFilter{Query: c.Query("q"), Published: c.Query("published"), Limit: limit, Offset: offset})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "failed to list products")
			return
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
		var usedBytes, releaseCount int64
		for _, v := range variants {
			rels := make([]gin.H, 0, len(releaseMap[v.ID]))
			for _, r := range releaseMap[v.ID] {
				usedBytes += r.SizeBytes
				releaseCount++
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
		okJSON(c, http.StatusOK, gin.H{"product": adminProductPayload(p), "variants": items, "usage": gin.H{"size_bytes": usedBytes, "release_count": releaseCount}})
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
		p, err := createAdminProduct(db, input, input.Published == nil || *input.Published, middleware.PrincipalFrom(c).TokenID)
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

// inputError is a caller mistake that maps to HTTP 400 rather than 500.
type inputError string

func (e inputError) Error() string { return string(e) }

func writeInputOrDBError(c *gin.Context, err error) {
	var ie inputError
	if errors.As(err, &ie) {
		errJSON(c, http.StatusBadRequest, "BAD_REQUEST", ie.Error())
		return
	}
	errJSON(c, http.StatusInternalServerError, "DB", err.Error())
}

// updateProductFields applies the non-empty fields of input to p and reloads it.
func updateProductFields(db *gorm.DB, p *store.Product, input adminProductInput) error {
	productWriteMu.Lock()
	defer productWriteMu.Unlock()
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
	if input.RetainReleases != nil {
		if *input.RetainReleases < 0 || *input.RetainReleases > maxRetainReleases {
			return inputError("retain_releases must be between 0 and 1000")
		}
		updates["retain_releases"] = *input.RetainReleases
	}
	if input.Slug != "" {
		slug := adminSlugify(input.Slug)
		if slug == "" {
			return inputError("invalid slug")
		}
		var existing store.Product
		if slug != p.Slug && db.Where("slug = ? AND id <> ?", slug, p.ID).First(&existing).Error == nil {
			return inputError("slug already exists")
		}
		updates["slug"] = slug
	}
	if input.AccessMode != nil || input.Password != nil {
		if err := applyAccessInput(*p, input.AccessMode, input.Password, updates); err != nil {
			return err
		}
	}
	return updateAdminProduct(db, p, updates)
}

func AdminUpdateProduct(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminProductInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid product payload")
			return
		}
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		if err := updateProductFields(db, &p, input); err != nil {
			writeInputOrDBError(c, err)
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

// variantFieldUpdates returns the column updates for the non-empty fields of input.
func variantFieldUpdates(input adminVariantInput) map[string]any {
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
	return updates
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
		if updates := variantFieldUpdates(input); len(updates) > 0 {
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

// deleteProductCascade removes a product with its variants, releases, token
// grants, and stored files.
func deleteProductCascade(db *gorm.DB, p store.Product) error {
	var releases []store.Release
	if err := db.Transaction(func(tx *gorm.DB) error {
		var vids []string
		if err := tx.Model(&store.Variant{}).Where("product_id = ?", p.ID).Pluck("id", &vids).Error; err != nil {
			return err
		}
		var err error
		if releases, err = deleteVariantsCascadeTx(tx, vids); err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&store.Variant{}).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&store.AccessTokenProduct{}).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&store.ProductWebhook{}).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&store.ShareLink{}).Error; err != nil {
			return err
		}
		return tx.Delete(&p).Error
	}); err != nil {
		return err
	}
	deleteReleaseFiles(db, releases)
	if p.IconPath != "" {
		_ = os.Remove(p.IconPath)
	}
	return nil
}

// deleteVariantCascade removes a variant with its releases and stored files.
func deleteVariantCascade(db *gorm.DB, v store.Variant) error {
	var releases []store.Release
	if err := db.Transaction(func(tx *gorm.DB) error {
		var e error
		if releases, e = deleteVariantsCascadeTx(tx, []string{v.ID}); e != nil {
			return e
		}
		return tx.Delete(&v).Error
	}); err != nil {
		return err
	}
	deleteReleaseFiles(db, releases)
	return nil
}

// deleteReleaseCascade removes a release, its provisioning profile, and its file.
func deleteReleaseCascade(db *gorm.DB, r store.Release) error {
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("release_id = ?", r.ID).Delete(&store.ProvisioningProfile{}).Error; err != nil {
			return err
		}
		return tx.Delete(&r).Error
	}); err != nil {
		return err
	}
	deleteReleaseFiles(db, []store.Release{r})
	return nil
}

const maxRetainReleases = 1000

// pruneVariantReleases deletes a variant's releases beyond the newest keep, in
// install-page order (build, then upload time). keepID, the release just
// uploaded, always stays and counts toward keep.
func pruneVariantReleases(db *gorm.DB, variantID, keepID string, keep int) error {
	if keep <= 0 {
		return nil
	}
	var releases []store.Release
	if err := db.Where("variant_id = ? AND id <> ?", variantID, keepID).Order("build desc, created_at desc").Find(&releases).Error; err != nil {
		return err
	}
	if len(releases) < keep {
		return nil
	}
	for _, r := range releases[keep-1:] {
		if err := deleteReleaseCascade(db, r); err != nil {
			return err
		}
	}
	return nil
}

func AdminDeleteProduct(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		if err := deleteProductCascade(db, p); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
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
		if err := deleteVariantCascade(db, v); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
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
		if err := deleteReleaseCascade(db, r); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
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

// releaseFieldUpdates validates a partial release update and returns its columns.
func releaseFieldUpdates(input adminReleaseUpdateInput) (map[string]any, error) {
	updates := map[string]any{}
	if input.Changelog != nil {
		updates["changelog"] = *input.Changelog
	}
	for col, v := range map[string]*string{"channel": input.Channel, "min_os": input.MinOS} {
		if v == nil {
			continue
		}
		if !validReleaseLabel(*v) {
			return nil, inputError("channel and min_os must be at most 64 characters without control characters")
		}
		updates[col] = *v
	}
	if len(updates) == 0 {
		return nil, inputError("specify at least one of changelog, channel, min_os")
	}
	return updates, nil
}

// AdminUpdateRelease partially updates release metadata: omitted fields are kept, "" clears a field.
func AdminUpdateRelease(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input adminReleaseUpdateInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid release payload")
			return
		}
		updates, err := releaseFieldUpdates(input)
		if err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", err.Error())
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

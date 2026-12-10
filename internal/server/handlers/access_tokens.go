package handlers

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server/middleware"
	"github.com/openprx/fenfa/internal/store"
)

// RequireProductAccess resolves the product behind the :productID, :variantID,
// or :releaseID route parameter and answers 404 when a personal token has not
// been granted that product, so other products' existence is not revealed.
func RequireProductAccess(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := middleware.PrincipalFrom(c)
		if principal.Admin {
			c.Next()
			return
		}
		productID, kind, err := routeProductID(db, c)
		if err != nil && !isMissingRecord(err) {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": err.Error()}})
			return
		}
		if err != nil || !principal.CanAccessProduct(productID) {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"ok": false, "error": gin.H{"code": "NOT_FOUND", "message": kind + " not found"}})
			return
		}
		c.Next()
	}
}

func routeProductID(db *gorm.DB, c *gin.Context) (string, string, error) {
	if key := c.Param("productID"); key != "" {
		p, err := findAdminProduct(db, key)
		return p.ID, "product", err
	}
	if id := c.Param("variantID"); id != "" {
		var v store.Variant
		err := db.Select("id, product_id").Where("id = ?", id).First(&v).Error
		return v.ProductID, "variant", err
	}
	var r store.Release
	if err := db.Select("id, variant_id").Where("id = ?", c.Param("releaseID")).First(&r).Error; err != nil {
		return "", "release", err
	}
	var v store.Variant
	err := db.Select("id, product_id").Where("id = ?", r.VariantID).First(&v).Error
	return v.ProductID, "release", err
}

type accessTokenInput struct {
	Name       *string   `json:"name"`
	ProductIDs *[]string `json:"product_ids"`
}

func accessTokenPayload(t store.AccessToken, products []store.Product) gin.H {
	ids := make([]string, 0, len(products))
	items := make([]gin.H, 0, len(products))
	for _, p := range products {
		ids = append(ids, p.ID)
		items = append(items, gin.H{"id": p.ID, "slug": p.Slug, "name": p.Name})
	}
	return gin.H{
		"id": t.ID, "name": t.Name, "token_prefix": t.TokenPrefix, "product_ids": ids, "products": items,
		"copyable": len(t.TokenCiphertext) > 0, "created_at": t.CreatedAt, "updated_at": t.UpdatedAt,
	}
}

// accessTokenScope binds a stored token ciphertext to its token ID.
const accessTokenScope = "access-token"

// setTokenSecret sets the hash and prefix for secret and, when key is set,
// its encrypted copy. Without a key the token can only be copied once.
func setTokenSecret(t *store.AccessToken, key []byte, secret string) error {
	t.TokenHash, t.TokenPrefix, t.TokenCiphertext = middleware.HashToken(secret), secret[:12], nil
	if len(key) == 0 {
		return nil
	}
	sealed, err := sealSigningSecret(key, accessTokenScope, t.ID, []byte(secret))
	t.TokenCiphertext = sealed
	return err
}

func tokenProducts(db *gorm.DB, tokenIDs []string) (map[string][]store.Product, error) {
	type row struct {
		TokenID string
		store.Product
	}
	var rows []row
	err := db.Table("access_token_products").
		Select("access_token_products.token_id, products.*").
		Joins("INNER JOIN products ON products.id = access_token_products.product_id").
		Where("access_token_products.token_id IN ?", tokenIDs).Order("products.name asc").Scan(&rows).Error
	out := make(map[string][]store.Product, len(tokenIDs))
	for _, r := range rows {
		out[r.TokenID] = append(out[r.TokenID], r.Product)
	}
	return out, err
}

// resolveTokenProducts maps product IDs or slugs to products, rejecting unknown keys.
func resolveTokenProducts(db *gorm.DB, keys []string) ([]store.Product, error) {
	seen := map[string]bool{}
	products := make([]store.Product, 0, len(keys))
	for _, key := range keys {
		p, err := findAdminProduct(db, key)
		if isMissingRecord(err) {
			return nil, inputError("product not found: " + strings.TrimSpace(key))
		}
		if err != nil {
			return nil, err
		}
		if !seen[p.ID] {
			seen[p.ID] = true
			products = append(products, p)
		}
	}
	return products, nil
}

func validTokenName(input *string) (string, error) {
	if input == nil {
		return "", inputError("name is required")
	}
	name := strings.TrimSpace(*input)
	if name == "" || utf8.RuneCountInString(name) > 128 {
		return "", inputError("name must be 1 to 128 characters")
	}
	return name, nil
}

func replaceTokenProducts(tx *gorm.DB, tokenID string, products []store.Product) error {
	if err := tx.Where("token_id = ?", tokenID).Delete(&store.AccessTokenProduct{}).Error; err != nil {
		return err
	}
	for _, p := range products {
		if err := tx.Create(&store.AccessTokenProduct{TokenID: tokenID, ProductID: p.ID}).Error; err != nil {
			return err
		}
	}
	return nil
}

func AdminListAccessTokens(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var tokens []store.AccessToken
		if err := db.Order("created_at asc").Find(&tokens).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		ids := make([]string, len(tokens))
		for i, t := range tokens {
			ids[i] = t.ID
		}
		products, err := tokenProducts(db, ids)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		items := make([]gin.H, 0, len(tokens))
		for _, t := range tokens {
			items = append(items, accessTokenPayload(t, products[t.ID]))
		}
		okJSON(c, http.StatusOK, gin.H{"items": items})
	}
}

// AdminCreateAccessToken returns the plaintext token; AdminGetAccessTokenSecret
// returns it again later when FENFA_SECRET_KEY is set.
func AdminCreateAccessToken(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input accessTokenInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid token payload")
			return
		}
		name, err := validTokenName(input.Name)
		if err != nil {
			writeInputOrDBError(c, err)
			return
		}
		var keys []string
		if input.ProductIDs != nil {
			keys = *input.ProductIDs
		}
		products, err := resolveTokenProducts(db, keys)
		if err != nil {
			writeInputOrDBError(c, err)
			return
		}
		secret := middleware.PersonalTokenPrefix + randHexN(24)
		t := store.AccessToken{ID: "tok_" + randHexN(8), Name: name}
		if err := setTokenSecret(&t, cfg.Server.SecretKey, secret); err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "could not store the token")
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&t).Error; err != nil {
				return err
			}
			return replaceTokenProducts(tx, t.ID, products)
		}); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		item := accessTokenPayload(t, products)
		item["token"] = secret
		okJSON(c, http.StatusCreated, gin.H{"token": item})
	}
}

// AdminUpdateAccessToken renames a token and/or replaces its product grants.
func AdminUpdateAccessToken(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input accessTokenInput
		if err := c.ShouldBindJSON(&input); err != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid token payload")
			return
		}
		var t store.AccessToken
		if err := db.Where("id = ?", c.Param("tokenID")).First(&t).Error; err != nil {
			if isMissingRecord(err) {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "token not found")
			} else {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			}
			return
		}
		var products []store.Product
		if input.ProductIDs != nil {
			var err error
			if products, err = resolveTokenProducts(db, *input.ProductIDs); err != nil {
				writeInputOrDBError(c, err)
				return
			}
		}
		if input.Name != nil {
			name, err := validTokenName(input.Name)
			if err != nil {
				writeInputOrDBError(c, err)
				return
			}
			t.Name = name
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&t).Update("name", t.Name).Error; err != nil {
				return err
			}
			if input.ProductIDs == nil {
				return nil
			}
			return replaceTokenProducts(tx, t.ID, products)
		}); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		granted, err := tokenProducts(db, []string{t.ID})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"token": accessTokenPayload(t, granted[t.ID])})
	}
}

// AdminRotateAccessToken replaces a token's secret and returns the new
// plaintext. The old secret stops working at once; the token ID, name, and
// product grants stay.
func AdminRotateAccessToken(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var t store.AccessToken
		if err := db.Where("id = ?", c.Param("tokenID")).First(&t).Error; err != nil {
			if isMissingRecord(err) {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "token not found")
			} else {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			}
			return
		}
		secret := middleware.PersonalTokenPrefix + randHexN(24)
		if err := setTokenSecret(&t, cfg.Server.SecretKey, secret); err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "could not store the token")
			return
		}
		if err := db.Model(&t).Updates(map[string]any{"token_hash": t.TokenHash, "token_prefix": t.TokenPrefix, "token_ciphertext": t.TokenCiphertext}).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		granted, err := tokenProducts(db, []string{t.ID})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		item := accessTokenPayload(t, granted[t.ID])
		item["token"] = secret
		okJSON(c, http.StatusOK, gin.H{"token": item})
	}
}

// AdminGetAccessTokenSecret returns a token's plaintext for an admin to copy.
// Tokens created or rotated without FENFA_SECRET_KEY were never stored.
func AdminGetAccessTokenSecret(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var t store.AccessToken
		if err := db.Where("id = ?", c.Param("tokenID")).First(&t).Error; err != nil {
			if isMissingRecord(err) {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "token not found")
			} else {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			}
			return
		}
		if len(t.TokenCiphertext) == 0 {
			errJSON(c, http.StatusConflict, "TOKEN_NOT_STORED", "this token was not stored; rotate it to get one that can be copied again")
			return
		}
		secret, err := openSigningSecret(cfg.Server.SecretKey, store.SigningSecret{Scope: accessTokenScope, Name: t.ID, Ciphertext: t.TokenCiphertext})
		if errors.Is(err, errNoSecretKey) {
			errJSON(c, http.StatusConflict, "SECRET_KEY_MISSING", err.Error())
			return
		}
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "token could not be decrypted; check FENFA_SECRET_KEY")
			return
		}
		okJSON(c, http.StatusOK, gin.H{"token": string(secret)})
	}
}

// AdminDeleteAccessToken revokes a token immediately.
func AdminDeleteAccessToken(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var t store.AccessToken
		if err := db.Where("id = ?", c.Param("tokenID")).First(&t).Error; err != nil {
			if isMissingRecord(err) {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "token not found")
			} else {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			}
			return
		}
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("token_id = ?", t.ID).Delete(&store.AccessTokenProduct{}).Error; err != nil {
				return err
			}
			return tx.Delete(&t).Error
		}); err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

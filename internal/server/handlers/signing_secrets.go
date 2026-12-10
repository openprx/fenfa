package handlers

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

const (
	teamSigningScope      = "team"
	maxSigningSecretBytes = 2 << 20
)

var (
	errNoSecretKey     = errors.New("FENFA_SECRET_KEY is not set; signing secrets cannot be stored or used")
	signingIdentifier  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)
	teamSecretNames    = map[string]bool{"ios-distribution.p12": true, "ios-distribution.password": true, "developer-id.p12": true, "developer-id.password": true}
	variantSecretNames = map[string]bool{"android.keystore": true, "store-password": true, "key-password": true}
	// teamSecretLayout maps team identities to the file names the signers read.
	teamSecretLayout = map[string]map[string]string{
		"ios":   {"ios-distribution.p12": "distribution.p12", "ios-distribution.password": "password", generatedIOSIdentity: "distribution.pem"},
		"macos": {"developer-id.p12": "developer-id.p12", "developer-id.password": "password"},
	}
)

// validSigningSecretName accepts team identities, Android keystore files, and
// per-bundle iOS profiles (profiles/<bundle ID>.mobileprovision).
func validSigningSecretName(scope, name string) bool {
	if scope == teamSigningScope {
		return teamSecretNames[name]
	}
	if variantSecretNames[name] {
		return true
	}
	id, ok := strings.CutPrefix(name, "profiles/")
	id, ok2 := strings.CutSuffix(id, ".mobileprovision")
	return ok && ok2 && signingIdentifier.MatchString(id)
}

// sealSigningSecret binds the ciphertext to its scope and name so rows cannot
// be swapped between variants.
func sealSigningSecret(key []byte, scope, name string, data []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, errNoSecretKey
	}
	gcm, err := signingCipher(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, data, []byte(scope+"\x00"+name)), nil
}

func openSigningSecret(key []byte, s store.SigningSecret) ([]byte, error) {
	if len(key) == 0 {
		return nil, errNoSecretKey
	}
	gcm, err := signingCipher(key)
	if err != nil {
		return nil, err
	}
	if len(s.Ciphertext) < gcm.NonceSize() {
		return nil, errors.New("signing secret is corrupt")
	}
	n := gcm.NonceSize()
	data, err := gcm.Open(nil, s.Ciphertext[:n], s.Ciphertext[n:], []byte(s.Scope+"\x00"+s.Name))
	if err != nil {
		return nil, errors.New("signing secret could not be decrypted; check FENFA_SECRET_KEY")
	}
	return data, nil
}

// saveSigningSecret seals data and inserts or replaces the scope/name row.
func saveSigningSecret(db *gorm.DB, key []byte, scope, name string, data []byte) (store.SigningSecret, error) {
	sealed, err := sealSigningSecret(key, scope, name, data)
	if err != nil {
		return store.SigningSecret{}, err
	}
	row := store.SigningSecret{Scope: scope, Name: name, Ciphertext: sealed, UpdatedAt: time.Now()}
	return row, db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}

func signingCipher(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// writeSigningMaterials decrypts the team identity for platform and the
// variant's own files into dir, using the FENFA_SIGNING_DIR file layout.
func writeSigningMaterials(dir string, key []byte, platform string, secrets []store.SigningSecret) error {
	if err := os.MkdirAll(filepath.Join(dir, "profiles"), 0o700); err != nil {
		return errors.New("could not create a private signing directory")
	}
	for _, s := range secrets {
		name := s.Name
		if s.Scope == teamSigningScope {
			if name = teamSecretLayout[platform][s.Name]; name == "" {
				continue
			}
		}
		data, err := openSigningSecret(key, s)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), data, 0o600); err != nil {
			return errors.New("could not stage signing material")
		}
	}
	return nil
}

func findVariant(c *gin.Context, db *gorm.DB) (store.Variant, bool) {
	var v store.Variant
	err := db.Where("id = ?", c.Param("variantID")).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not found")
		return v, false
	}
	if err != nil {
		errJSON(c, http.StatusInternalServerError, "DB", err.Error())
		return v, false
	}
	return v, true
}

func AdminGetVariantSigning(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, ok := findVariant(c, db)
		if !ok {
			return
		}
		var p store.SigningPolicy
		if err := db.Where("variant_id = ?", v.ID).Limit(1).Find(&p).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		if p.VariantID == "" {
			okJSON(c, http.StatusOK, gin.H{"enabled": false, "policy": nil})
			return
		}
		okJSON(c, http.StatusOK, gin.H{"enabled": true, "policy": p})
	}
}

func AdminPutVariantSigning(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, ok := findVariant(c, db)
		if !ok {
			return
		}
		var in struct {
			Identifier string `json:"identifier"`
			KeyAlias   string `json:"key_alias"`
		}
		if c.ShouldBindJSON(&in) != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid JSON body")
			return
		}
		in.Identifier, in.KeyAlias = strings.TrimSpace(in.Identifier), strings.TrimSpace(in.KeyAlias)
		switch {
		case v.Platform != "ios" && v.Platform != "android" && v.Platform != "macos":
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "server-side signing supports iOS, Android, and macOS variants")
			return
		case v.Platform != "macos" && !signingIdentifier.MatchString(in.Identifier):
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "identifier must be the bundle ID or package name to sign")
			return
		case v.Platform == "android" && in.KeyAlias == "":
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "Android signing requires key_alias")
			return
		}
		p := store.SigningPolicy{VariantID: v.ID, Identifier: in.Identifier, KeyAlias: in.KeyAlias, UpdatedAt: time.Now()}
		if err := db.Save(&p).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"enabled": true, "policy": p})
	}
}

// AdminDeleteVariantSigning turns signing off but keeps the variant's secrets:
// losing an Android keystore would make in-place upgrades impossible.
func AdminDeleteVariantSigning(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, ok := findVariant(c, db)
		if !ok {
			return
		}
		if err := db.Where("variant_id = ?", v.ID).Delete(&store.SigningPolicy{}).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"enabled": false})
	}
}

// AdminListSigningSecrets lists names and update times only; secret contents
// are never returned by any endpoint. secret_key_configured tells the console
// whether new secrets can be stored.
func AdminListSigningSecrets(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var rows []store.SigningSecret
		q := db.Select("scope, name, updated_at").Order("scope, name")
		if scope := c.Query("scope"); scope != "" {
			q = q.Where("scope = ?", scope)
		}
		if err := q.Find(&rows).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"items": rows, "secret_key_configured": len(cfg.Server.SecretKey) > 0})
	}
}

// AdminPutSigningSecret stores one file (multipart "file") or short text such
// as a password (form field "value") under scope and name.
func AdminPutSigningSecret(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		scope, name := c.PostForm("scope"), c.PostForm("name")
		if !validSigningSecretName(scope, name) {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "unsupported signing secret scope or name")
			return
		}
		if name == "ios-distribution.p12" && hasIOSIdentity(c, db, generatedIOSIdentity) {
			return
		}
		if scope != teamSigningScope {
			if err := db.Where("id = ?", scope).First(&store.Variant{}).Error; err != nil {
				errJSON(c, http.StatusNotFound, "NOT_FOUND", "variant not found")
				return
			}
		}
		data := []byte(c.PostForm("value"))
		if fh, err := c.FormFile("file"); err == nil {
			if fh.Size > maxSigningSecretBytes {
				errJSON(c, http.StatusRequestEntityTooLarge, "TOO_LARGE", "signing secret is too large")
				return
			}
			f, err := fh.Open()
			if err != nil {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "could not read the uploaded file")
				return
			}
			data, err = io.ReadAll(io.LimitReader(f, maxSigningSecretBytes))
			f.Close()
			if err != nil {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "could not read the uploaded file")
				return
			}
		}
		if len(data) == 0 {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "provide the secret as a file or value")
			return
		}
		row, err := saveSigningSecret(db, cfg.Server.SecretKey, scope, name, data)
		if errors.Is(err, errNoSecretKey) {
			errJSON(c, http.StatusConflict, "SECRET_KEY_MISSING", err.Error())
			return
		}
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "could not store the signing secret")
			return
		}
		okJSON(c, http.StatusOK, gin.H{"scope": scope, "name": name, "updated_at": row.UpdatedAt})
	}
}

func AdminDeleteSigningSecret(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		res := db.Where("scope = ? AND name = ?", c.Query("scope"), c.Query("name")).Delete(&store.SigningSecret{})
		if res.Error != nil {
			errJSON(c, http.StatusInternalServerError, "DB", res.Error.Error())
			return
		}
		if res.RowsAffected == 0 {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "signing secret not found")
			return
		}
		okJSON(c, http.StatusOK, gin.H{"deleted": true})
	}
}

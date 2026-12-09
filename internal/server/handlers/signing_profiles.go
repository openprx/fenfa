package handlers

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/apple"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

// adHocProfileFetcher returns a function that creates an Ad Hoc profile for a
// bundle ID with the team's App Store Connect key: it registers the bundle ID
// if needed, embeds the uploaded distribution certificate and every enabled
// Ad Hoc device, and stores the profile encrypted for the variant.
func adHocProfileFetcher(db *gorm.DB, key []byte, settings store.SystemSettings, variantID string) func(string, *x509.Certificate) ([]byte, error) {
	var client *apple.Client
	var certID string
	return func(id string, cert *x509.Certificate) ([]byte, error) {
		if client == nil {
			c, err := apple.NewClient(settings.AppleKeyID, settings.AppleIssuerID, settings.ApplePrivateKey, settings.AppleTeamID)
			if err != nil {
				return nil, errors.New("App Store Connect API key is not configured in system settings")
			}
			certs, err := c.ListDistributionCertificates()
			if err != nil {
				return nil, err
			}
			for _, item := range certs {
				if der, _ := base64.StdEncoding.DecodeString(item.Attributes.CertificateContent); bytes.Equal(der, cert.Raw) {
					certID = item.ID
				}
			}
			if certID == "" {
				return nil, errors.New("the uploaded distribution identity is not an active certificate of this Apple team")
			}
			client = c
		}
		bundle, err := client.FindBundleID(id)
		if err == nil && bundle == nil {
			bundle, err = client.CreateBundleID(id, bundleIDName(id))
		}
		if err != nil {
			return nil, err
		}
		devices, err := client.AdHocDeviceIDs()
		if err != nil {
			return nil, err
		}
		_, content, err := client.CreateAdHocProfile(bundle.ID, id, certID, devices, time.Now())
		if err != nil {
			return nil, err
		}
		if _, err := saveSigningSecret(db, key, variantID, "profiles/"+id+".mobileprovision", content); err != nil {
			return nil, errors.New("could not store the new Ad Hoc profile")
		}
		return content, nil
	}
}

// generatedIOSIdentity is the team secret holding a certificate Fenfa
// requested itself: a PEM private key plus certificate (Go cannot write .p12).
const generatedIOSIdentity = "ios-distribution.pem"

var iosCertificateMu sync.Mutex

// hasIOSIdentity writes an error and reports true when any of names is
// already stored, so the team keeps a single iOS distribution identity.
func hasIOSIdentity(c *gin.Context, db *gorm.DB, names ...string) bool {
	var n int64
	if err := db.Model(&store.SigningSecret{}).Where("scope = ? AND name IN ?", teamSigningScope, names).Count(&n).Error; err != nil {
		errJSON(c, http.StatusInternalServerError, "DB", err.Error())
		return true
	}
	if n > 0 {
		errJSON(c, http.StatusConflict, "IDENTITY_EXISTS", "an iOS distribution identity is already stored; delete it first")
		return true
	}
	return false
}

// AdminCreateIOSCertificate requests an Apple Distribution certificate with
// the App Store Connect key and stores it with a key generated here. Each
// certificate uses one of the team's few slots, so this runs only on request.
func AdminCreateIOSCertificate(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		iosCertificateMu.Lock()
		defer iosCertificateMu.Unlock()
		secretKey := cfg.Server.SecretKey
		if len(secretKey) == 0 {
			errJSON(c, http.StatusConflict, "SECRET_KEY_MISSING", errNoSecretKey.Error())
			return
		}
		if hasIOSIdentity(c, db, "ios-distribution.p12", generatedIOSIdentity) {
			return
		}
		settings, _ := getCachedSettings(db)
		client, err := apple.NewClient(settings.AppleKeyID, settings.AppleIssuerID, settings.ApplePrivateKey, settings.AppleTeamID)
		if err != nil {
			errJSON(c, http.StatusBadRequest, "APPLE_NOT_CONFIGURED", "App Store Connect API key is not configured in system settings")
			return
		}
		pk, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "could not generate a private key")
			return
		}
		csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "Fenfa"}}, pk)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "INTERNAL", "could not create a certificate signing request")
			return
		}
		res, err := client.CreateDistributionCertificate(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})))
		if err != nil {
			errJSON(c, http.StatusBadGateway, "APPLE", "Apple refused the certificate request: "+err.Error())
			return
		}
		// From here a certificate slot is used: revoke it if it cannot be kept.
		fail := func(msg string) {
			if client.RevokeCertificate(res.ID) != nil {
				msg += "; revoke certificate " + res.ID + " in the Apple Developer site"
			}
			errJSON(c, http.StatusBadGateway, "APPLE", msg)
		}
		der, _ := base64.StdEncoding.DecodeString(res.Attributes.CertificateContent)
		cert, err := x509.ParseCertificate(der)
		if err != nil || !pk.PublicKey.Equal(cert.PublicKey) {
			fail("Apple returned a certificate that does not match the request")
			return
		}
		keyDER, err := x509.MarshalPKCS8PrivateKey(pk)
		if err != nil {
			fail("could not encode the private key")
			return
		}
		bundle := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
		if _, err := saveSigningSecret(db, secretKey, teamSigningScope, generatedIOSIdentity, bundle); err != nil {
			fail("could not store the new certificate")
			return
		}
		okJSON(c, http.StatusOK, gin.H{"certificate_id": res.ID, "serial_number": res.Attributes.SerialNumber, "expires_at": cert.NotAfter})
	}
}

// bundleIDName keeps letters, digits, and spaces, which Apple accepts in
// bundle ID descriptions.
func bundleIDName(id string) string {
	return "Fenfa " + strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return r
		}
		return ' '
	}, id)
}

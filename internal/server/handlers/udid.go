package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

const (
	pendingDeviceCookie    = "fenfa_udid_pending"
	registeredDeviceCookie = "fenfa_udid_device"
	deviceRegistrationTTL  = 365 * 24 * time.Hour
)

func deviceTokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func setDeviceCookie(c *gin.Context, name, value string, age time.Duration) {
	secure := c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https"
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(name, value, int(age.Seconds()), "/", "", secure, true)
}

func UDIDStatus(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		db := db.WithContext(c.Request.Context())
		variantID, appID := c.Query("variant"), c.Query("app")
		var registration store.UDIDNonce
		bound := false
		now := time.Now()
		for _, name := range []string{pendingDeviceCookie, registeredDeviceCookie} {
			token, _ := c.Cookie(name)
			if len(token) != 64 {
				continue
			}
			query := db.Where("browser_token_hash = ? AND used = ? AND created_at > ?", deviceTokenHash(token), true, now.Add(-deviceRegistrationTTL)).
				Where("device_id IN (?)", db.Model(&store.IOSDevice{}).Select("id"))
			if name == pendingDeviceCookie {
				query = query.Where("expires_at > ?", now)
			}
			err := query.Take(&registration).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": "device lookup failed"}})
				return
			}
			bound = true
			if name == pendingDeviceCookie {
				setDeviceCookie(c, registeredDeviceCookie, token, time.Until(registration.CreatedAt.Add(deviceRegistrationTTL)))
				setDeviceCookie(c, pendingDeviceCookie, "", -time.Second)
			}
			break
		}
		// Support existing clients with a recent callback nonce for the original variant only.
		if nonce := c.Query("nonce"); !bound && nonce != "" {
			err := db.Where("nonce = ? AND used = ? AND expires_at > ? AND (browser_token_hash = '' OR browser_token_hash IS NULL)", nonce, true, now).Take(&registration).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": "device lookup failed"}})
				return
			}
			bound = err == nil &&
				(variantID == "" || registration.VariantID == variantID) &&
				(appID == "" || registration.AppID == appID)
		}

		deviceID := ""
		if bound {
			deviceID = registration.DeviceID
		}
		eligibility, err := releaseEligibility(db, variantID, c.Query("release"), deviceID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": "eligibility lookup failed"}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"bound": bound, "eligibility": eligibility}})
	}
}

// releaseEligibility reports whether the selected build can be installed by the
// registered device. A missing profile or unknown device yields "unknown".
func releaseEligibility(db *gorm.DB, variantID, releaseID, deviceID string) (string, error) {
	if variantID == "" || releaseID == "" {
		return "unknown", nil
	}

	var profile store.ProvisioningProfile
	err := db.Joins("JOIN releases ON releases.id = provisioning_profiles.release_id").
		Joins("JOIN variants ON variants.id = releases.variant_id").
		Joins("JOIN products ON products.id = variants.product_id").
		Where("releases.id = ? AND releases.variant_id = ? AND variants.published AND products.published", releaseID, variantID).
		First(&profile).Error
	if err == gorm.ErrRecordNotFound {
		return "unknown", nil
	}
	if err != nil {
		return "", err
	}

	if (!profile.ExpirationDate.IsZero() && !time.Now().Before(profile.ExpirationDate)) ||
		(profile.ProfileType == "app-store" && profile.ProvisionedDevices == "") {
		return "unavailable", nil
	}
	if profile.ProvisionsAllDevices {
		return "eligible", nil
	}

	var devices []string
	if profile.ProvisionedDevices != "" {
		_ = json.Unmarshal([]byte(profile.ProvisionedDevices), &devices)
	}
	if deviceID == "" {
		return "unknown", nil
	}

	var device store.IOSDevice
	if err := db.Select("ud_id").Where("id = ?", deviceID).First(&device).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return "unknown", nil
		}
		return "", err
	}
	for _, udid := range devices {
		if strings.EqualFold(udid, device.UDID) {
			return "eligible", nil
		}
	}
	return "unavailable", nil
}

func UDIDProfile(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		nonce := randHex(16)

		// Get system settings from database
		var settings store.SystemSettings
		primaryDomain := resolvePublicDomains(c, db, cfg).Primary
		organization := cfg.GetOrganization()

		if err := db.Where("id = ?", "default").First(&settings).Error; err == nil {
			if settings.Organization != "" {
				organization = settings.Organization
			}
		}

		// The product context is used only to return to the selected release.
		appID, variantID := c.Query("app"), c.Query("variant")
		if variantID == "" && appID != "" {
			if ctx, err := loadVariantContextByLegacyAppID(db, appID); err == nil {
				variantID = ctx.Variant.ID
			}
		}
		if variantID != "" {
			ctx, err := loadVariantProductContext(db, variantID)
			if err != nil || ctx.Variant.Platform != "ios" || !ctx.Variant.Published || !ctx.Product.Published {
				c.String(http.StatusNotFound, "iOS variant not found")
				return
			}
			appID = ""
			if ctx.Variant.LegacyAppID != nil {
				appID = *ctx.Variant.LegacyAppID
			}
		} else if appID != "" {
			var app store.App
			if err := db.First(&app, "id = ? AND platform = ? AND published = ?", appID, "ios", true).Error; err != nil {
				c.String(http.StatusNotFound, "iOS app not found")
				return
			}
		}

		// Safari keeps a separate token. The callback nonce travels through Settings
		// and may appear in request logs, so it must never grant a browser session.
		browserToken := randHex(32)
		now := time.Now()
		nonceRecord := store.UDIDNonce{
			Nonce: nonce, AppID: appID, VariantID: variantID, ReleaseID: c.Query("release"),
			BrowserTokenHash: deviceTokenHash(browserToken), CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute),
		}
		if err := db.WithContext(c.Request.Context()).Create(&nonceRecord).Error; err != nil {
			c.String(http.StatusInternalServerError, "could not start device registration")
			return
		}
		setDeviceCookie(c, pendingDeviceCookie, browserToken, 10*time.Minute)
		cb := primaryDomain + "/udid/callback?nonce=" + nonce

		c.Header("Cache-Control", "no-store")
		c.Header("Content-Type", "application/x-apple-aspen-config")
		c.Header("Content-Disposition", "attachment; filename=\"profile.mobileconfig\"")
		c.String(http.StatusOK, mobileconfig(cb, organization, cfg.GetBundleIDPrefix()+".profile-service",
			organization+" - Device Registration", "Register this device for app installation on this Fenfa site.",
			[]string{"UDID", "PRODUCT", "VERSION", "DEVICE_NAME"}, nonce))
	}
}

// DeviceInfo holds parsed device information from UDID callback
type DeviceInfo struct {
	UDID       string
	Product    string
	Version    string
	DeviceName string
}

// extractDeviceInfo parses all device attributes from the callback plist
func extractDeviceInfo(s string) DeviceInfo {
	info := DeviceInfo{}
	// Parse UDID
	if m := regexp.MustCompile(`(?i)<key>UDID</key>\s*<string>([A-Fa-f0-9-]+)</string>`).FindStringSubmatch(s); len(m) > 1 {
		info.UDID = m[1]
	}
	// Parse PRODUCT (device model identifier like iPhone14,2)
	if m := regexp.MustCompile(`(?i)<key>PRODUCT</key>\s*<string>([^<]+)</string>`).FindStringSubmatch(s); len(m) > 1 {
		info.Product = m[1]
	}
	// Parse VERSION (iOS version)
	if m := regexp.MustCompile(`(?i)<key>VERSION</key>\s*<string>([^<]+)</string>`).FindStringSubmatch(s); len(m) > 1 {
		info.Version = m[1]
	}
	// Parse DEVICE_NAME (user's device name)
	if m := regexp.MustCompile(`(?i)<key>DEVICE_NAME</key>\s*<string>([^<]+)</string>`).FindStringSubmatch(s); len(m) > 1 {
		info.DeviceName = m[1]
	}
	return info
}

func UDIDCallback(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		nonce := c.Query("nonce")
		now := time.Now()
		var registration store.UDIDNonce
		db := db.WithContext(c.Request.Context())
		err := db.Where("nonce = ? AND expires_at > ?", nonce, now).Take(&registration).Error
		if nonce == "" || errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": gin.H{"code": "INVALID_NONCE", "message": "invalid or expired nonce"}})
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "registration lookup failed")
			return
		}

		if !registration.Used {
			body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
			if err != nil {
				c.String(http.StatusBadRequest, "invalid registration payload")
				return
			}
			info := extractDeviceInfo(string(body))
			if info.UDID == "" {
				c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": gin.H{"code": "BAD_REQUEST", "message": "udid not found"}})
				return
			}

			err = db.Transaction(func(tx *gorm.DB) error {
				// Claim the callback before any device writes so retries cannot overwrite it.
				result := tx.Model(&store.UDIDNonce{}).Where("nonce = ? AND used = ?", nonce, false).Update("used", true)
				if result.Error != nil || result.RowsAffected == 0 {
					return result.Error
				}
				var device store.IOSDevice
				err := tx.Where("ud_id = ?", info.UDID).Take(&device).Error
				switch {
				case errors.Is(err, gorm.ErrRecordNotFound):
					device = store.IOSDevice{ID: "dev_" + randHex(8), UDID: info.UDID, DeviceName: info.DeviceName,
						Model: info.Product, OSVersion: info.Version, VerifiedAt: &now, LastIP: c.ClientIP()}
					if err := tx.Create(&device).Error; err != nil {
						return err
					}
				case err != nil:
					return err
				default:
					updates := map[string]any{"last_ip": c.ClientIP(), "verified_at": now}
					if info.DeviceName != "" {
						updates["device_name"] = gorm.Expr("COALESCE(NULLIF(device_name, ''), ?)", info.DeviceName)
					}
					if info.Product != "" {
						updates["model"] = info.Product
					}
					if info.Version != "" {
						updates["os_version"] = info.Version
					}
					if err := tx.Model(&device).Updates(updates).Error; err != nil {
						return err
					}
				}
				if registration.VariantID != "" || registration.AppID != "" {
					var binding store.DeviceAppBinding
					query := tx.Where("ud_id = ?", info.UDID)
					if registration.VariantID != "" {
						query = query.Where("variant_id = ?", registration.VariantID)
					} else {
						query = query.Where("app_id = ?", registration.AppID)
					}
					if err := query.Attrs(store.DeviceAppBinding{ID: "bind_" + randHex(8), UDID: info.UDID,
						DeviceID: device.ID, AppID: registration.AppID, VariantID: registration.VariantID}).FirstOrCreate(&binding).Error; err != nil {
						return err
					}
				}
				return tx.Model(&registration).Update("device_id", device.ID).Error
			})
			if err != nil {
				c.String(http.StatusInternalServerError, "could not save device registration")
				return
			}
		}

		// Profile Service expects a 301 back to Safari, including on callback retries.
		primaryDomain := resolvePublicDomains(c, db, cfg).Primary
		respondPermanentRedirect(c, buildUDIDRedirectURL(db, primaryDomain, registration.VariantID, registration.AppID, registration.ReleaseID))
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// generateUUID generates a standard UUID v4 (RFC 4122) in UPPERCASE
// Format: XXXXXXXX-XXXX-4XXX-YXXX-XXXXXXXXXXXX
// where X is any hexadecimal digit and Y is one of 8, 9, A, or B
func generateUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)

	// Set version (4) and variant bits according to RFC 4122
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // Variant is 10

	// Use uppercase hex encoding (Apple standard)
	uuid := hex.EncodeToString(b[0:4]) + "-" +
		hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" +
		hex.EncodeToString(b[8:10]) + "-" +
		hex.EncodeToString(b[10:16])

	// Convert to uppercase
	return toUpperHex(uuid)
}

// toUpperHex converts hex string to uppercase
func toUpperHex(s string) string {
	result := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'f' {
			result[i] = c - 32 // Convert to uppercase
		} else {
			result[i] = c
		}
	}
	return string(result)
}

func xmlEscape(s string) string {
	// Escape special characters for XML text nodes
	return html.EscapeString(s)
}

func loadVariantContextByLegacyAppID(db *gorm.DB, appID string) (releaseVariantContext, error) {
	var variant store.Variant
	if err := db.Where("legacy_app_id = ?", appID).First(&variant).Error; err != nil {
		return releaseVariantContext{}, err
	}
	var product store.Product
	if err := db.Where("id = ?", variant.ProductID).First(&product).Error; err != nil {
		return releaseVariantContext{}, err
	}
	return releaseVariantContext{Variant: variant, Product: product}, nil
}

func buildUDIDRedirectURL(db *gorm.DB, primaryDomain, variantID, appID, releaseID string) string {
	if variantID != "" {
		if ctx, err := loadVariantProductContext(db, variantID); err == nil {
			query := url.Values{"udid_bound": {"1"}, "variant": {variantID}}
			if releaseID != "" {
				query.Set("r", releaseID)
			}
			return primaryDomain + "/products/" + productPathKey(ctx.Product) + "?" + query.Encode()
		}
	}
	if appID != "" {
		return primaryDomain + "/apps/" + appID + "?udid_bound=1"
	}
	return primaryDomain + "/?udid_bound=1"
}

func respondPermanentRedirect(c *gin.Context, redirectURL string) {
	c.Header("Location", redirectURL)
	c.Status(http.StatusMovedPermanently)
	c.Writer.WriteHeaderNow()
}

func mobileconfig(callbackURL, organization, payloadIdentifier, displayName, description string, deviceAttrs []string, challenge string) string {
	// Generate proper UUID (Apple requires UPPERCASE)
	payloadUUID := generateUUID()

	// Set defaults
	if organization == "" {
		organization = "Device Registration"
	}
	if displayName == "" {
		displayName = "Profile Service"
	}
	if description == "" {
		description = "Install this profile to register your device for app installation."
	}
	if payloadIdentifier == "" {
		payloadIdentifier = "com.example.profile-service"
	}
	if len(deviceAttrs) == 0 {
		deviceAttrs = []string{"UDID", "PRODUCT", "VERSION", "DEVICE_NAME", "SERIAL"}
	}

	// Escape values for XML text nodes
	escCallback := xmlEscape(callbackURL)
	escOrg := xmlEscape(organization)
	escDisplay := xmlEscape(displayName)
	escDescription := xmlEscape(description)
	escPayloadUUID := xmlEscape(payloadUUID)
	escPayloadIdentifier := xmlEscape(payloadIdentifier)

	// Build DeviceAttributes XML
	attrsXML := ""
	for _, a := range deviceAttrs {
		attrsXML += "\n\t\t<string>" + xmlEscape(a) + "</string>"
	}

	// Optional Challenge
	challengeXML := ""
	if challenge != "" {
		challengeXML = "\n\t<key>Challenge</key>\n\t<string>" + xmlEscape(challenge) + "</string>"
	}

	// Profile Service format (flat structure, NOT nested in PayloadContent array)
	// This is the correct format for UDID enrollment as per Apple documentation
	// Reference: https://github.com/MerchV/Get-iOS-UDID
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadContent</key>
	<dict>
		<key>URL</key>
		<string>` + escCallback + `</string>` + challengeXML + `
		<key>DeviceAttributes</key>
		<array>` + attrsXML + `
		</array>
	</dict>
	<key>PayloadOrganization</key>
	<string>` + escOrg + `</string>
	<key>PayloadDisplayName</key>
	<string>` + escDisplay + `</string>
	<key>PayloadVersion</key>
	<integer>1</integer>
	<key>PayloadUUID</key>
	<string>` + escPayloadUUID + `</string>
	<key>PayloadIdentifier</key>
	<string>` + escPayloadIdentifier + `</string>
	<key>PayloadDescription</key>
	<string>` + escDescription + `</string>
	<key>PayloadType</key>
	<string>Profile Service</string>
</dict>
</plist>`
}

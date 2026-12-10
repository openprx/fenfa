package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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

var (
	reUDID      = regexp.MustCompile(`(?i)<key>UDID</key>\s*<string>([A-Fa-f0-9-]{4,64})</string>`)
	reProduct   = regexp.MustCompile(`(?i)<key>PRODUCT</key>\s*<string>([^<]+)</string>`)
	reVersion   = regexp.MustCompile(`(?i)<key>VERSION</key>\s*<string>([^<]+)</string>`)
	reDevName   = regexp.MustCompile(`(?i)<key>DEVICE_NAME</key>\s*<string>([^<]+)</string>`)
	reChallenge = regexp.MustCompile(`(?i)<key>CHALLENGE</key>\s*<string>([^<]+)</string>`)
)

func deviceTokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func setDeviceCookie(c *gin.Context, name, value string, age time.Duration) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(name, value, int(age.Seconds()), "/", "", requestScheme(c.Request) == "https", true)
}

func UDIDStatus(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		qdb := db.WithContext(c.Request.Context())
		variantID, appID := c.Query("variant"), c.Query("app")
		var reg store.UDIDNonce
		bound, now := false, time.Now()
		for _, name := range []string{pendingDeviceCookie, registeredDeviceCookie} {
			token, _ := c.Cookie(name)
			if len(token) != 64 {
				continue
			}
			q := qdb.Where("browser_token_hash = ? AND used = ? AND created_at > ?", deviceTokenHash(token), true, now.Add(-deviceRegistrationTTL)).
				Where("device_id IN (?)", qdb.Model(&store.IOSDevice{}).Select("id"))
			if name == pendingDeviceCookie {
				q = q.Where("expires_at > ?", now)
			}
			err := q.Take(&reg).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				errJSON(c, http.StatusInternalServerError, "DB", "device lookup failed")
				return
			}
			bound = true
			if name == pendingDeviceCookie {
				setDeviceCookie(c, registeredDeviceCookie, token, time.Until(reg.CreatedAt.Add(deviceRegistrationTTL)))
				setDeviceCookie(c, pendingDeviceCookie, "", -time.Second)
			}
			break
		}
		if nonce := c.Query("nonce"); !bound && nonce != "" {
			err := qdb.Where("nonce = ? AND used = ? AND expires_at > ? AND (browser_token_hash = '' OR browser_token_hash IS NULL)", nonce, true, now).Take(&reg).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				errJSON(c, http.StatusInternalServerError, "DB", "device lookup failed")
				return
			}
			bound = err == nil && (variantID == "" || reg.VariantID == variantID) && (appID == "" || reg.AppID == appID)
		}
		deviceID := ""
		if bound {
			deviceID = reg.DeviceID
		}
		elig, err := releaseEligibility(qdb, variantID, c.Query("release"), deviceID)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "eligibility lookup failed")
			return
		}
		okJSON(c, http.StatusOK, gin.H{"bound": bound, "eligibility": elig})
	}
}

func loadCachedElig(db *gorm.DB, variantID, releaseID string) (cachedElig, error) {
	key := "elig:" + variantID + "\x00" + releaseID
	ce, gen, ok := cacheGet[cachedElig](db, key)
	if ok {
		return ce, nil
	}
	var p store.ProvisioningProfile
	err := db.Select("provisioning_profiles.expiration_date, provisioning_profiles.profile_type, provisioning_profiles.provisions_all_devices, provisioning_profiles.provisioned_devices").
		Joins("JOIN releases ON releases.id = provisioning_profiles.release_id").
		Joins("JOIN variants ON variants.id = releases.variant_id").
		Joins("JOIN products ON products.id = variants.product_id").
		Where("releases.id = ? AND releases.variant_id = ? AND variants.published AND products.published", releaseID, variantID).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return cachedElig{}, nil
	}
	if err != nil {
		return cachedElig{}, err
	}
	ce = cachedElig{
		found: true, allDevices: p.ProvisionsAllDevices, udids: make(map[string]struct{}),
		expiresAt: p.ExpirationDate, storeOnly: p.ProfileType == "app-store" && p.ProvisionedDevices == "",
	}
	if p.ProvisionedDevices != "" {
		var devs []string
		if json.Unmarshal([]byte(p.ProvisionedDevices), &devs) == nil {
			for _, u := range devs {
				ce.udids[strings.ToLower(u)] = struct{}{}
			}
		}
	}
	cachePut(db, key, gen, ce)
	return ce, nil
}

func releaseEligibility(db *gorm.DB, variantID, releaseID, deviceID string) (string, error) {
	if variantID == "" || releaseID == "" {
		return "unknown", nil
	}
	ce, err := loadCachedElig(db, variantID, releaseID)
	if err != nil || !ce.found {
		return "unknown", err
	}
	if ce.storeOnly || (!ce.expiresAt.IsZero() && !time.Now().Before(ce.expiresAt)) {
		return "unavailable", nil
	}
	if ce.allDevices {
		return "eligible", nil
	}
	if deviceID == "" {
		return "unknown", nil
	}
	var dev store.IOSDevice
	if err := db.Select("ud_id").Where("id = ?", deviceID).First(&dev).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "unknown", nil
		}
		return "", err
	}
	if _, ok := ce.udids[strings.ToLower(dev.UDID)]; ok {
		return "eligible", nil
	}
	return "unavailable", nil
}

func UDIDProfile(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		nonce := randHexN(16)
		primaryDomain := resolvePublicDomains(c, db, cfg).Primary
		org := cfg.GetOrganization()
		if s, ok := getCachedSettings(db); ok && s.Organization != "" {
			org = s.Organization
		}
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
			if !requireFileAccess(c, db, ctx.Product) {
				return
			}
			appID = ""
			if ctx.Variant.LegacyAppID != nil {
				appID = *ctx.Variant.LegacyAppID
			}
		} else if appID != "" {
			if db.First(&store.App{}, "id = ? AND platform = ? AND published = ?", appID, "ios", true).Error != nil || legacyAppLocked(db, appID) {
				c.String(http.StatusNotFound, "iOS app not found")
				return
			}
		}
		browserToken, now := randHexN(32), time.Now()
		rec := store.UDIDNonce{
			Nonce: nonce, AppID: appID, VariantID: variantID, ReleaseID: c.Query("release"),
			BrowserTokenHash: deviceTokenHash(browserToken), CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute),
		}
		if db.WithContext(c.Request.Context()).Create(&rec).Error != nil {
			c.String(http.StatusInternalServerError, "could not start device registration")
			return
		}
		setDeviceCookie(c, pendingDeviceCookie, browserToken, 10*time.Minute)
		c.Header("Cache-Control", "no-store")
		c.Header("Content-Type", "application/x-apple-aspen-config")
		c.Header("Content-Disposition", `attachment; filename="profile.mobileconfig"`)
		c.String(http.StatusOK, mobileconfig(primaryDomain+"/udid/callback?nonce="+nonce, org, cfg.GetBundleIDPrefix()+".profile-service",
			org+" - Device Registration", "Register this device for app installation on this Fenfa site.",
			[]string{"UDID", "PRODUCT", "VERSION", "DEVICE_NAME"}, nonce))
	}
}

type DeviceInfo struct {
	UDID, Product, Version, DeviceName, Challenge string
}

func extractDeviceInfo(s string) DeviceInfo {
	sub := func(re *regexp.Regexp, unesc bool) string {
		if m := re.FindStringSubmatch(s); len(m) > 1 {
			if unesc {
				return html.UnescapeString(m[1])
			}
			return m[1]
		}
		return ""
	}
	return DeviceInfo{
		UDID: sub(reUDID, false), Product: sub(reProduct, true), Version: sub(reVersion, true),
		DeviceName: sub(reDevName, true), Challenge: sub(reChallenge, true),
	}
}

func UDIDCallback(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		nonce, now, qdb := c.Query("nonce"), time.Now(), db.WithContext(c.Request.Context())
		var reg store.UDIDNonce
		err := qdb.Where("nonce = ? AND expires_at > ?", nonce, now).Take(&reg).Error
		if nonce == "" || errors.Is(err, gorm.ErrRecordNotFound) {
			errJSON(c, http.StatusBadRequest, "INVALID_NONCE", "invalid or expired nonce")
			return
		}
		if err != nil {
			c.String(http.StatusInternalServerError, "registration lookup failed")
			return
		}
		if !reg.Used {
			body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
			if err != nil {
				c.String(http.StatusBadRequest, "invalid registration payload")
				return
			}
			info := extractDeviceInfo(string(body))
			if info.UDID == "" {
				errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "udid not found")
				return
			}
			if info.Challenge != "" && info.Challenge != nonce {
				errJSON(c, http.StatusBadRequest, "INVALID_NONCE", "challenge mismatch")
				return
			}
			var pending *store.IOSDevice // set when an admin should register the device with Apple
			err = qdb.Transaction(func(tx *gorm.DB) error {
				res := tx.Model(&store.UDIDNonce{}).Where("nonce = ? AND used = ?", nonce, false).Update("used", true)
				if res.Error != nil || res.RowsAffected == 0 {
					return res.Error
				}
				var dev store.IOSDevice
				err := tx.Where("ud_id = ?", info.UDID).Take(&dev).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					dev = store.IOSDevice{ID: "dev_" + randHexN(8), UDID: info.UDID, DeviceName: info.DeviceName, Model: info.Product, OSVersion: info.Version, VerifiedAt: &now, LastIP: c.ClientIP()}
					if err := tx.Create(&dev).Error; err != nil {
						return err
					}
				} else if err != nil {
					return err
				} else {
					up := map[string]any{"last_ip": c.ClientIP(), "verified_at": now}
					if info.DeviceName != "" {
						up["device_name"] = gorm.Expr("COALESCE(NULLIF(device_name, ''), ?)", info.DeviceName)
					}
					if info.Product != "" {
						up["model"] = info.Product
					}
					if info.Version != "" {
						up["os_version"] = info.Version
					}
					if err := tx.Model(&dev).Updates(up).Error; err != nil {
						return err
					}
				}
				if reg.VariantID != "" || reg.AppID != "" {
					q := tx.Where("ud_id = ?", info.UDID)
					if reg.VariantID != "" {
						q = q.Where("variant_id = ?", reg.VariantID)
					} else {
						q = q.Where("app_id = ?", reg.AppID)
					}
					var b store.DeviceAppBinding
					res := q.Attrs(store.DeviceAppBinding{ID: "bind_" + randHexN(8), UDID: info.UDID, DeviceID: dev.ID, AppID: reg.AppID, VariantID: reg.VariantID}).FirstOrCreate(&b)
					if res.Error != nil {
						return res.Error
					}
					if res.RowsAffected > 0 && reg.VariantID != "" && !dev.AppleRegistered {
						pending = &dev
					}
				}
				return tx.Model(&reg).Update("device_id", dev.ID).Error
			})
			if err != nil {
				c.String(http.StatusInternalServerError, "could not save device registration")
				return
			}
			if pending != nil {
				go notifyPendingDevice(db, cfg, reg.VariantID, *pending)
			}
		}
		primary := resolvePublicDomains(c, qdb, cfg).Primary
		c.Header("Location", buildUDIDRedirectURL(qdb, primary, reg.VariantID, reg.AppID, reg.ReleaseID))
		c.Status(http.StatusMovedPermanently)
		c.Writer.WriteHeaderNow()
	}
}

func generateUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]))
}

func loadVariantContextByLegacyAppID(db *gorm.DB, appID string) (releaseVariantContext, error) {
	var v store.Variant
	if err := db.Where("legacy_app_id = ?", appID).First(&v).Error; err != nil {
		return releaseVariantContext{}, err
	}
	var p store.Product
	return releaseVariantContext{Variant: v, Product: p}, db.Where("id = ?", v.ProductID).First(&p).Error
}

func buildUDIDRedirectURL(db *gorm.DB, primary, variantID, appID, releaseID string) string {
	if variantID != "" {
		if ctx, err := loadVariantProductContext(db, variantID); err == nil {
			q := url.Values{"udid_bound": {"1"}, "variant": {variantID}}
			if releaseID != "" {
				q.Set("r", releaseID)
			}
			return primary + "/products/" + productPathKey(ctx.Product) + "?" + q.Encode()
		}
	}
	if appID != "" {
		return primary + "/apps/" + appID + "?udid_bound=1"
	}
	return primary + "/?udid_bound=1"
}

func mobileconfig(callbackURL, org, payloadID, displayName, desc string, attrs []string, challenge string) string {
	org = coalesceFirstNonEmpty(org, "Device Registration")
	displayName = coalesceFirstNonEmpty(displayName, "Profile Service")
	desc = coalesceFirstNonEmpty(desc, "Install this profile to register your device for app installation.")
	payloadID = coalesceFirstNonEmpty(payloadID, "com.example.profile-service")
	if len(attrs) == 0 {
		attrs = []string{"UDID", "PRODUCT", "VERSION", "DEVICE_NAME", "SERIAL"}
	}
	var attrsXML strings.Builder
	for _, a := range attrs {
		attrsXML.WriteString("\n\t\t<string>" + xmlEscapeText(a) + "</string>")
	}
	challengeXML := ""
	if challenge != "" {
		challengeXML = "\n\t<key>Challenge</key>\n\t<string>" + xmlEscapeText(challenge) + "</string>"
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>PayloadContent</key><dict><key>URL</key><string>%s</string>%s<key>DeviceAttributes</key><array>%s</array></dict><key>PayloadOrganization</key><string>%s</string><key>PayloadDisplayName</key><string>%s</string><key>PayloadVersion</key><integer>1</integer><key>PayloadUUID</key><string>%s</string><key>PayloadIdentifier</key><string>%s</string><key>PayloadDescription</key><string>%s</string><key>PayloadType</key><string>Profile Service</string></dict></plist>`,
		xmlEscapeText(callbackURL), challengeXML, attrsXML.String(), xmlEscapeText(org), xmlEscapeText(displayName), generateUUID(), xmlEscapeText(payloadID), xmlEscapeText(desc))
}

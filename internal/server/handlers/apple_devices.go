package handlers

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/apple"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

func getAppleClient(db *gorm.DB) (*apple.Client, error) {
	s, ok := getCachedSettings(db)
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return apple.NewClient(s.AppleKeyID, s.AppleIssuerID, s.ApplePrivateKey, s.AppleTeamID)
}

func safeDeviceName(d store.IOSDevice) string {
	return coalesceFirstNonEmpty(d.DeviceName, d.Model, apple.DefaultDeviceName(d.UDID))
}

func registerDeviceWithApple(db *gorm.DB, client *apple.Client, d *store.IOSDevice) (string, string, error) {
	if d.AppleRegistered {
		return d.AppleDeviceID, "Device already registered", nil
	}
	existing, err := client.FindDeviceByUDID(d.UDID)
	if err != nil {
		return "", "", fmt.Errorf("failed to check device: %w", err)
	}
	var appleID string
	if existing != nil {
		appleID = existing.ID
	} else if created, err := client.RegisterDevice(d.UDID, safeDeviceName(*d)); err != nil {
		return "", "", fmt.Errorf("failed to register device: %w", err)
	} else {
		appleID = created.ID
	}
	if err := db.Model(d).Updates(map[string]any{"apple_registered": true, "apple_registered_at": time.Now(), "apple_device_id": appleID}).Error; err != nil {
		return "", "", fmt.Errorf("failed to update device status: %w", err)
	}
	return appleID, "Device registered successfully", nil
}

func AppleStatus(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		s, ok := getCachedSettings(db)
		if !ok {
			okJSON(c, http.StatusOK, gin.H{"configured": false, "connected": false, "message": "Settings not found"})
			return
		}
		if s.AppleKeyID == "" || s.AppleIssuerID == "" || s.ApplePrivateKey == "" {
			okJSON(c, http.StatusOK, gin.H{"configured": false, "connected": false, "message": "Apple API credentials not configured"})
			return
		}
		client, err := apple.NewClient(s.AppleKeyID, s.AppleIssuerID, s.ApplePrivateKey, s.AppleTeamID)
		if err != nil {
			okJSON(c, http.StatusOK, gin.H{"configured": true, "connected": false, "message": "Failed to create client: " + err.Error()})
			return
		}
		if err := client.TestConnection(); err != nil {
			okJSON(c, http.StatusOK, gin.H{"configured": true, "connected": false, "message": "Connection test failed: " + err.Error()})
			return
		}
		okJSON(c, http.StatusOK, gin.H{"configured": true, "connected": true, "message": "Connected successfully"})
	}
}

func AppleListDevices(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		client, err := getAppleClient(db)
		if err != nil {
			errJSON(c, http.StatusBadRequest, "APPLE_NOT_CONFIGURED", "Apple API not configured: "+err.Error())
			return
		}
		devices, err := client.ListDevices()
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "APPLE_API_ERROR", "Failed to list devices: "+err.Error())
			return
		}
		okJSON(c, http.StatusOK, devices)
	}
}

func RegisterDeviceToApple(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.Param("id")
		if id == "" {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "Device ID is required")
			return
		}
		var dev store.IOSDevice
		if db.Where("id = ?", id).First(&dev).Error != nil {
			errJSON(c, http.StatusNotFound, "DEVICE_NOT_FOUND", "Device not found")
			return
		}
		if dev.AppleRegistered {
			okJSON(c, http.StatusOK, gin.H{"message": "Device already registered", "apple_device_id": dev.AppleDeviceID})
			return
		}
		client, err := getAppleClient(db)
		if err != nil {
			errJSON(c, http.StatusBadRequest, "APPLE_NOT_CONFIGURED", "Apple API not configured: "+err.Error())
			return
		}
		appleID, msg, err := registerDeviceWithApple(db, client, &dev)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "APPLE_REGISTER_FAILED", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"message": msg, "apple_device_id": appleID, "resigning": resignForNewDevices(db, cfg, []string{dev.UDID})})
	}
}

func BatchRegisterDevicesToApple(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			DeviceIDs []string `json:"device_ids"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || len(req.DeviceIDs) == 0 {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "No device IDs provided")
			return
		}
		client, err := getAppleClient(db)
		if err != nil {
			errJSON(c, http.StatusBadRequest, "APPLE_NOT_CONFIGURED", "Apple API not configured: "+err.Error())
			return
		}
		var devs []store.IOSDevice
		db.Where("id IN ?", req.DeviceIDs).Find(&devs)
		byID := make(map[string]store.IOSDevice, len(devs))
		for _, d := range devs {
			byID[d.ID] = d
		}
		results := make([]map[string]any, 0, len(req.DeviceIDs))
		okCount, failCount := 0, 0
		var udids []string
		for _, id := range req.DeviceIDs {
			res := map[string]any{"device_id": id}
			if dev, exists := byID[id]; !exists {
				res["success"], res["error"] = false, "Device not found"
				failCount++
			} else if appleID, msg, err := registerDeviceWithApple(db, client, &dev); err != nil {
				res["success"], res["error"] = false, err.Error()
				failCount++
			} else {
				res["success"], res["message"], res["apple_device_id"] = true, msg, appleID
				okCount++
				udids = append(udids, dev.UDID)
			}
			results = append(results, res)
		}
		okJSON(c, http.StatusOK, gin.H{"success_count": okCount, "fail_count": failCount, "results": results, "resigning": resignForNewDevices(db, cfg, udids)})
	}
}

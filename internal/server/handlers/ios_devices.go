package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/store"
)

func AdminRenameIOSDevice(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input struct {
			Name string `json:"device_name"`
		}
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": gin.H{"code": "BAD_REQUEST", "message": "请输入设备名称"}})
			return
		}
		name := strings.TrimSpace(input.Name)
		if name == "" || utf8.RuneCountInString(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
			c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": gin.H{"code": "BAD_REQUEST", "message": "设备名称须为 1 至 128 个字符，且不能包含控制字符"}})
			return
		}
		result := db.WithContext(c.Request.Context()).Model(&store.IOSDevice{}).
			Where("id = ?", c.Param("id")).Update("device_name", name)
		switch {
		case result.Error != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"ok": false, "error": gin.H{"code": "DB", "message": "设备名称保存失败"}})
		case result.RowsAffected == 0:
			c.JSON(http.StatusNotFound, gin.H{"ok": false, "error": gin.H{"code": "DEVICE_NOT_FOUND", "message": "设备不存在"}})
		default:
			c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"device_name": name}})
		}
	}
}

// AdminListIOSDevices returns a JSON list of iOS devices (UDIDs) with basic filters
func AdminListIOSDevices(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Filter by app_id / variant_id (uses DeviceAppBinding table)
		appID := c.Query("app_id")
		variantID := c.Query("variant_id")
		var q *gorm.DB

		if variantID != "" {
			q = db.Model(&store.IOSDevice{}).
				Joins("INNER JOIN device_app_bindings ON device_app_bindings.ud_id = ios_devices.ud_id").
				Where("device_app_bindings.variant_id = ?", variantID)
		} else if appID != "" {
			q = db.Model(&store.IOSDevice{}).
				Joins("INNER JOIN device_app_bindings ON device_app_bindings.ud_id = ios_devices.ud_id").
				Where("device_app_bindings.app_id = ?", appID)
		} else {
			q = db.Model(&store.IOSDevice{})
		}

		// Filters: from/to by created_at
		const layout = "2006-01-02"
		if from := c.Query("from"); from != "" {
			if t, err := time.Parse(layout, from); err == nil {
				q = q.Where("ios_devices.created_at >= ?", t)
			}
		}
		if to := c.Query("to"); to != "" {
			if t, err := time.Parse(layout, to); err == nil {
				q = q.Where("ios_devices.created_at < ?", t.Add(24*time.Hour))
			}
		}

		// Text search in several columns
		if s := c.Query("q"); s != "" {
			like := "%" + s + "%"
			// Column name is ud_id in DB
			q = q.Where("ios_devices.ud_id LIKE ? OR ios_devices.device_name LIKE ? OR ios_devices.model LIKE ? OR ios_devices.os_version LIKE ?", like, like, like, like)
		}

		var total int64
		q.Count(&total)

		// Pagination
		limit := 100
		if v := c.Query("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 1000 {
				limit = n
			}
		}
		offset := 0
		if v := c.Query("offset"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				offset = n
			}
		}

		var ds []store.IOSDevice
		if err := q.Order("ios_devices.created_at desc").Limit(limit).Offset(offset).Find(&ds).Error; err != nil {
			c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"items": []gin.H{}, "total": 0}})
			return
		}

		items := make([]gin.H, 0, len(ds))
		for _, d := range ds {
			items = append(items, gin.H{
				"id":                  d.ID,
				"udid":                d.UDID,
				"device_name":         d.DeviceName,
				"model":               d.Model,
				"os_version":          d.OSVersion,
				"created_at":          d.CreatedAt,
				"verified_at":         d.VerifiedAt,
				"apple_registered":    d.AppleRegistered,
				"apple_registered_at": d.AppleRegisteredAt,
				"apple_device_id":     d.AppleDeviceID,
			})
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"items": items, "total": total}})
	}
}

// AdminListVariants returns every variant grouped with its product name so
// that admin event records can label all platforms, not only iOS.
func AdminListVariants(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var variants []store.Variant
		if err := db.Order("sort_order asc, created_at asc").Find(&variants).Error; err != nil {
			c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"items": []gin.H{}}})
			return
		}

		var products []store.Product
		db.Find(&products)
		productNames := make(map[string]string, len(products))
		for _, product := range products {
			productNames[product.ID] = product.Name
		}

		items := make([]gin.H, 0, len(variants))
		for _, variant := range variants {
			items = append(items, gin.H{
				"id":             variant.ID,
				"platform":       variant.Platform,
				"arch":           variant.Arch,
				"installer_type": variant.InstallerType,
				"identifier":     variant.Identifier,
				"display_name":   variant.DisplayName,
				"product_id":     variant.ProductID,
				"product_name":   productNames[variant.ProductID],
			})
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"items": items}})
	}
}

// AdminListIOSVariants returns a list of iOS variants for the device filter dropdown
func AdminListIOSVariants(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var variants []store.Variant
		if err := db.Where("platform = ?", "ios").Order("created_at asc").Find(&variants).Error; err != nil {
			c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"items": []gin.H{}}})
			return
		}

		items := make([]gin.H, 0, len(variants))
		for _, variant := range variants {
			var product store.Product
			if err := db.Where("id = ?", variant.ProductID).First(&product).Error; err != nil {
				continue
			}
			items = append(items, gin.H{
				"id":           variant.ID,
				"identifier":   variant.Identifier,
				"display_name": variant.DisplayName,
				"product_id":   product.ID,
				"product_name": product.Name,
			})
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "data": gin.H{"items": items}})
	}
}

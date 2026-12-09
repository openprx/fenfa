package handlers

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/server/middleware"
	"github.com/openprx/fenfa/internal/store"
)

func PostEvent(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		var in struct {
			Type      string         `json:"type"`
			AppID     string         `json:"app_id"`
			VariantID string         `json:"variant_id"`
			ReleaseID string         `json:"release_id"`
			Extra     map[string]any `json:"extra"`
		}
		if err := c.ShouldBindJSON(&in); err != nil || in.Type == "" || (in.AppID == "" && in.VariantID == "" && in.ReleaseID == "") {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "invalid event payload")
			return
		}
		b, _ := json.Marshal(in.Extra)
		_ = db.Create(&store.Event{Type: in.Type, AppID: in.AppID, VariantID: in.VariantID, ReleaseID: in.ReleaseID, IP: c.ClientIP(), UA: c.Request.UserAgent(), Extra: string(b), Ts: time.Now()}).Error
		c.JSON(http.StatusCreated, gin.H{"ok": true})
	}
}

// eventFilter selects events by exact column values and a YYYY-MM-DD date range.
type eventFilter struct{ AppID, VariantID, ReleaseID, Type, From, To string }

func eventFilterFromQuery(c *gin.Context) eventFilter {
	return eventFilter{c.Query("app_id"), c.Query("variant_id"), c.Query("release_id"), c.Query("type"), c.Query("from"), c.Query("to")}
}

func eventFilterQuery(db *gorm.DB, f eventFilter) *gorm.DB {
	q := db.Model(&store.Event{})
	for _, kv := range [][2]string{{"app_id", f.AppID}, {"variant_id", f.VariantID}, {"release_id", f.ReleaseID}, {"type", f.Type}} {
		if kv[1] != "" {
			q = q.Where(kv[0]+" = ?", kv[1])
		}
	}
	return applyDateRange(q, "ts", f.From, f.To)
}

func listEvents(db *gorm.DB, f eventFilter, limit, offset int) ([]gin.H, int64, error) {
	q := eventFilterQuery(db, f)
	var total int64
	var evs []store.Event
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := q.Order("ts desc").Limit(limit).Offset(offset).Find(&evs).Error; err != nil {
		return nil, 0, err
	}
	items := make([]gin.H, 0, len(evs))
	for _, e := range evs {
		items = append(items, gin.H{"ts": e.Ts, "type": e.Type, "app_id": e.AppID, "variant_id": e.VariantID, "release_id": e.ReleaseID, "ip": e.IP, "ua": e.UA, "extra": e.Extra})
	}
	return items, total, nil
}

func AdminListEvents(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Not cached: event writes skip cache invalidation (see cacheFor).
		limit, offset := parseLimitOffset(c, 100, 1000)
		items, total, err := listEvents(db, eventFilterFromQuery(c), limit, offset)
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", "failed to list events")
			return
		}
		body, err := json.Marshal(gin.H{"ok": true, "data": gin.H{"items": items, "total": total}})
		if err != nil {
			errJSON(c, http.StatusInternalServerError, "ENCODE", err.Error())
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
	}
}

func applyDateRange(q *gorm.DB, col, from, to string) *gorm.DB {
	if t, err := time.Parse("2006-01-02", from); from != "" && err == nil {
		q = q.Where(col+" >= ?", t)
	}
	if t, err := time.Parse("2006-01-02", to); to != "" && err == nil {
		q = q.Where(col+" < ?", t.Add(24*time.Hour))
	}
	return q
}

func parseLimitOffset(c *gin.Context, defLimit, maxLimit int) (int, int) {
	limit, offset := defLimit, 0
	if n, err := strconv.Atoi(c.Query("limit")); err == nil && n > 0 && n <= maxLimit {
		limit = n
	}
	if n, err := strconv.Atoi(c.Query("offset")); err == nil && n >= 0 {
		offset = n
	}
	return limit, offset
}

func AdminRenameIOSDevice(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input struct {
			Name string `json:"device_name"`
		}
		if c.ShouldBindJSON(&input) != nil {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "请输入设备名称")
			return
		}
		name := strings.TrimSpace(input.Name)
		if name == "" || utf8.RuneCountInString(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
			errJSON(c, http.StatusBadRequest, "BAD_REQUEST", "设备名称须为 1 至 128 个字符，且不能包含控制字符")
			return
		}
		res := db.WithContext(c.Request.Context()).Model(&store.IOSDevice{}).Where("id = ?", c.Param("id")).Update("device_name", name)
		switch {
		case res.Error != nil:
			errJSON(c, http.StatusInternalServerError, "DB", "设备名称保存失败")
		case res.RowsAffected == 0:
			errJSON(c, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在")
		default:
			okJSON(c, http.StatusOK, gin.H{"device_name": name})
		}
	}
}

// deviceFilter selects bound iOS devices; Query matches UDID, name, model, or OS.
type deviceFilter struct{ VariantID, AppID, Query, From, To string }

func listIOSDevices(db *gorm.DB, f deviceFilter, limit, offset int) ([]gin.H, int64, error) {
	q := db.Model(&store.IOSDevice{})
	if f.VariantID != "" {
		q = q.Joins("INNER JOIN device_app_bindings ON device_app_bindings.ud_id = ios_devices.ud_id").Where("device_app_bindings.variant_id = ?", f.VariantID)
	} else if f.AppID != "" {
		q = q.Joins("INNER JOIN device_app_bindings ON device_app_bindings.ud_id = ios_devices.ud_id").Where("device_app_bindings.app_id = ?", f.AppID)
	}
	q = applyDateRange(q, "ios_devices.created_at", f.From, f.To)
	if f.Query != "" {
		like := "%" + f.Query + "%"
		q = q.Where("ios_devices.ud_id LIKE ? OR ios_devices.device_name LIKE ? OR ios_devices.model LIKE ? OR ios_devices.os_version LIKE ?", like, like, like, like)
	}
	var total int64
	q.Count(&total)
	var ds []store.IOSDevice
	if err := q.Order("ios_devices.created_at desc").Limit(limit).Offset(offset).Find(&ds).Error; err != nil {
		return nil, 0, err
	}
	items := make([]gin.H, 0, len(ds))
	for _, d := range ds {
		items = append(items, gin.H{
			"id": d.ID, "udid": d.UDID, "device_name": d.DeviceName, "model": d.Model, "os_version": d.OSVersion,
			"created_at": d.CreatedAt, "verified_at": d.VerifiedAt, "apple_registered": d.AppleRegistered,
			"apple_registered_at": d.AppleRegisteredAt, "apple_device_id": d.AppleDeviceID,
		})
	}
	return items, total, nil
}

func AdminListIOSDevices(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit, offset := parseLimitOffset(c, 100, 1000)
		items, total, err := listIOSDevices(db, deviceFilter{c.Query("variant_id"), c.Query("app_id"), c.Query("q"), c.Query("from"), c.Query("to")}, limit, offset)
		if err != nil {
			okJSON(c, http.StatusOK, gin.H{"items": []gin.H{}, "total": 0})
			return
		}
		okJSON(c, http.StatusOK, gin.H{"items": items, "total": total})
	}
}

func listVariantsWithProduct(db *gorm.DB, iosOnly bool) gin.HandlerFunc {
	type row struct {
		ID, Platform, Arch, InstallerType, Identifier, DisplayName, ProductID, ProductName string
	}
	return func(c *gin.Context) {
		q := db.Table("variants").Select("variants.id, variants.platform, variants.arch, variants.installer_type, variants.identifier, variants.display_name, variants.product_id, products.name AS product_name")
		if iosOnly {
			q = q.Joins("INNER JOIN products ON products.id = variants.product_id").Where("variants.platform = ?", "ios").Order("variants.created_at asc")
		} else {
			q = q.Joins("LEFT JOIN products ON products.id = variants.product_id").Order("variants.sort_order asc, variants.created_at asc")
		}
		q = productScope(q, "variants.product_id", middleware.PrincipalFrom(c))
		var rows []row
		if q.Scan(&rows).Error != nil {
			okJSON(c, http.StatusOK, gin.H{"items": []gin.H{}})
			return
		}
		items := make([]gin.H, 0, len(rows))
		for _, r := range rows {
			it := gin.H{"id": r.ID, "identifier": r.Identifier, "display_name": r.DisplayName, "product_id": r.ProductID, "product_name": r.ProductName}
			if !iosOnly {
				it["platform"], it["arch"], it["installer_type"] = r.Platform, r.Arch, r.InstallerType
			}
			items = append(items, it)
		}
		okJSON(c, http.StatusOK, gin.H{"items": items})
	}
}

func AdminListVariants(db *gorm.DB) gin.HandlerFunc    { return listVariantsWithProduct(db, false) }
func AdminListIOSVariants(db *gorm.DB) gin.HandlerFunc { return listVariantsWithProduct(db, true) }

func streamCSV(c *gin.Context, filename string, header []string, emit func(write func(...string))) {
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", safeContentDisposition(filename))
	w := csv.NewWriter(c.Writer)
	_ = w.Write(header)
	emit(func(cols ...string) {
		for i, s := range cols {
			cols[i] = safeCSVCell(s)
		}
		_ = w.Write(cols)
	})
	w.Flush()
}

func ExportReleases(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		streamCSV(c, "releases.csv", []string{"app_id", "variant_id", "release_id", "version", "build", "created_at", "size_bytes", "sha256", "download_count", "channel"}, func(write func(...string)) {
			q := applyDateRange(db.Model(&store.Release{}), "created_at", c.Query("from"), c.Query("to"))
			for _, col := range []string{"app_id", "variant_id"} {
				if v := c.Query(col); v != "" {
					q = q.Where(col+" = ?", v)
				}
			}
			if rows, err := q.Order("build desc, created_at desc").Rows(); err == nil {
				defer rows.Close()
				for rows.Next() {
					var r store.Release
					if db.ScanRows(rows, &r) == nil {
						write(r.AppID, r.VariantID, r.ID, r.Version, strconv.FormatInt(r.Build, 10), r.CreatedAt.Format("2006-01-02 15:04:05"), strconv.FormatInt(r.SizeBytes, 10), r.SHA256, strconv.FormatInt(r.DownloadCount, 10), r.Channel)
					}
				}
			}
		})
	}
}

func ExportEvents(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		streamCSV(c, "events.csv", []string{"ts", "type", "app_id", "variant_id", "release_id", "ip", "ua", "extra"}, func(write func(...string)) {
			if rows, err := eventFilterQuery(db, eventFilterFromQuery(c)).Order("ts desc").Rows(); err == nil {
				defer rows.Close()
				for rows.Next() {
					var e store.Event
					if db.ScanRows(rows, &e) == nil {
						write(e.Ts.Format("2006-01-02 15:04:05"), e.Type, e.AppID, e.VariantID, e.ReleaseID, e.IP, e.UA, e.Extra)
					}
				}
			}
		})
	}
}

func ExportIOSDevices(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		streamCSV(c, "ios_devices.csv", []string{"udid", "device_name", "model", "os_version", "created_at", "verified_at"}, func(write func(...string)) {
			q := db.Model(&store.IOSDevice{})
			if appID, vid := c.Query("app_id"), c.Query("variant_id"); appID != "" || vid != "" {
				q = q.Joins("INNER JOIN device_app_bindings ON device_app_bindings.ud_id = ios_devices.ud_id")
				if appID != "" {
					q = q.Where("device_app_bindings.app_id = ?", appID)
				}
				if vid != "" {
					q = q.Where("device_app_bindings.variant_id = ?", vid)
				}
				q = q.Distinct("ios_devices.*")
			}
			if rows, err := applyDateRange(q, "ios_devices.created_at", c.Query("from"), c.Query("to")).Order("ios_devices.created_at desc").Rows(); err == nil {
				defer rows.Close()
				for rows.Next() {
					var d store.IOSDevice
					if db.ScanRows(rows, &d) == nil {
						ver := ""
						if d.VerifiedAt != nil {
							ver = d.VerifiedAt.Format("2006-01-02 15:04:05")
						}
						write(d.UDID, d.DeviceName, d.Model, d.OSVersion, d.CreatedAt.Format("2006-01-02 15:04:05"), ver)
					}
				}
			}
		})
	}
}

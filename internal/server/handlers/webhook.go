package handlers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

// A product's uploads are announced together once no new release has arrived
// for webhookQuietPeriod, so one multi-platform release becomes one message.
const (
	webhookQuietPeriod  = 2 * time.Minute
	webhookPollInterval = 30 * time.Second
	webhookMaxBackoff   = time.Hour
	webhookChangelogMax = 1500 // runes of each changelog shown in a DingTalk card

	webhookEventRelease = "release.published"
	webhookEventDevice  = "device.pending"
	webhookEventTest    = "test"
)

var webhookHTTP = &http.Client{
	Timeout: 10 * time.Second,
	// A redirect could send the message somewhere the admin did not configure.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type webhookProduct struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type webhookRelease struct {
	ID          string    `json:"id"`
	VariantID   string    `json:"variant_id"`
	Platform    string    `json:"platform"`
	Arch        string    `json:"arch,omitempty"`
	Version     string    `json:"version"`
	Build       int64     `json:"build"`
	Channel     string    `json:"channel,omitempty"`
	Changelog   string    `json:"changelog"`
	SizeBytes   int64     `json:"size_bytes"`
	SHA256      string    `json:"sha256"`
	CreatedAt   time.Time `json:"created_at"`
	PageURL     string    `json:"page_url"`
	DownloadURL string    `json:"download_url"`
}

// webhookDevice is an iOS device waiting for an admin to register it with Apple.
type webhookDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	OSVersion string `json:"os_version"`
	AdminURL  string `json:"admin_url"`
}

// webhookPayload is the body sent to "json" webhooks.
type webhookPayload struct {
	Event    string           `json:"event"`
	Product  webhookProduct   `json:"product"`
	Releases []webhookRelease `json:"releases"`
	Device   *webhookDevice   `json:"device,omitempty"`
}

// RunWebhookNotifier announces new releases to product webhooks until the
// process exits. Progress is kept in ProductWebhook.NotifiedAt, so a restart
// neither loses nor repeats an announcement.
func RunWebhookNotifier(db *gorm.DB, cfg *config.Config) {
	n := &webhookNotifier{db: db, cfg: cfg, retry: map[string]webhookRetry{}}
	for range time.Tick(webhookPollInterval) {
		n.deliverPending(context.Background(), time.Now())
	}
}

type webhookRetry struct {
	failures int
	next     time.Time
}

type webhookNotifier struct {
	db    *gorm.DB
	cfg   *config.Config
	retry map[string]webhookRetry // in memory: a restart retries at once
}

func (n *webhookNotifier) deliverPending(ctx context.Context, now time.Time) {
	var hooks []store.ProductWebhook
	if err := n.db.Find(&hooks).Error; err != nil {
		log.Printf("[webhook] load webhooks: %v", err)
		return
	}
	for _, h := range hooks {
		if r, ok := n.retry[h.ProductID]; ok && now.Before(r.next) {
			continue
		}
		if err := n.deliver(ctx, h, now); err != nil {
			r := n.retry[h.ProductID]
			r.failures++
			wait := webhookMaxBackoff
			if r.failures <= 6 {
				wait = min(time.Minute<<(r.failures-1), webhookMaxBackoff)
			}
			r.next = now.Add(wait)
			n.retry[h.ProductID] = r
			log.Printf("[webhook] product %s: %v; retrying in %s", h.ProductID, err, wait)
			continue
		}
		delete(n.retry, h.ProductID)
	}
}

// deliver sends one message for h's unannounced releases once the newest is
// older than the quiet period, then moves the cursor past them. Releases on
// unpublished products or variants are skipped, not saved for later.
func (n *webhookNotifier) deliver(ctx context.Context, h store.ProductWebhook, now time.Time) error {
	var p store.Product
	if err := n.db.Where("id = ?", h.ProductID).First(&p).Error; err != nil {
		return err
	}
	variants, err := loadWebhookVariants(n.db, p.ID)
	if err != nil || len(variants) == 0 {
		return err
	}
	ids := make([]string, 0, len(variants))
	for id := range variants {
		ids = append(ids, id)
	}
	var rels []store.Release
	if err := n.db.Where("variant_id IN ? AND created_at > ?", ids, h.NotifiedAt).Order("created_at").Find(&rels).Error; err != nil {
		return err
	}
	if len(rels) == 0 || now.Sub(rels[len(rels)-1].CreatedAt) < webhookQuietPeriod {
		return nil
	}
	cursor := rels[len(rels)-1].CreatedAt
	visible := make([]store.Release, 0, len(rels))
	for _, r := range rels {
		if p.Published && variants[r.VariantID].Published {
			visible = append(visible, r)
		}
	}
	if len(visible) > 0 {
		if err := sendWebhook(ctx, h, buildWebhookPayload(n.db, n.cfg, webhookEventRelease, p, variants, visible)); err != nil {
			return err
		}
	}
	return n.db.Model(&store.ProductWebhook{}).Where("product_id = ?", h.ProductID).Update("notified_at", cursor).Error
}

func loadWebhookVariants(db *gorm.DB, productID string) (map[string]store.Variant, error) {
	var vs []store.Variant
	if err := db.Where("product_id = ?", productID).Find(&vs).Error; err != nil {
		return nil, err
	}
	m := make(map[string]store.Variant, len(vs))
	for _, v := range vs {
		m[v.ID] = v
	}
	return m, nil
}

func buildWebhookPayload(db *gorm.DB, cfg *config.Config, event string, p store.Product, variants map[string]store.Variant, rels []store.Release) webhookPayload {
	d := publicDomainsForRequest(db, cfg, nil)
	key := productPathKey(p)
	out := webhookPayload{
		Event:    event,
		Product:  webhookProduct{ID: p.ID, Slug: p.Slug, Name: p.Name, URL: d.Primary + "/products/" + key},
		Releases: make([]webhookRelease, 0, len(rels)),
	}
	for _, r := range rels {
		v := variants[r.VariantID]
		page := fmt.Sprintf("%s/products/%s?r=%s&variant=%s", d.Primary, key, r.ID, r.VariantID)
		download := d.DownloadBase + "/d/" + r.ID
		if !isPublicProduct(p) { // Direct downloads need a grant; the install page asks for it.
			download = page
		}
		out.Releases = append(out.Releases, webhookRelease{
			ID: r.ID, VariantID: r.VariantID, Platform: v.Platform, Arch: v.Arch, Version: r.Version, Build: r.Build,
			Channel: r.Channel, Changelog: strings.TrimSpace(r.Changelog), SizeBytes: r.SizeBytes, SHA256: r.SHA256, CreatedAt: r.CreatedAt,
			PageURL: page, DownloadURL: download,
		})
	}
	return out
}

var platformNames = map[string]string{"ios": "iOS", "android": "Android", "macos": "macOS", "windows": "Windows", "linux": "Linux"}

// dingTalkActionCard renders the payload as a DingTalk actionCard: a markdown
// summary with one button per platform and one for the install page.
func dingTalkActionCard(pl webhookPayload) gin.H {
	if pl.Device != nil {
		return dingTalkDeviceCard(pl)
	}
	title := pl.Product.Name + " 新版本"
	if n := len(pl.Releases); n > 0 {
		title += " " + pl.Releases[n-1].Version
	}
	if pl.Event == webhookEventTest {
		title = "[测试] " + title
	}
	perPlatform := map[string]int{}
	changelogs := map[string]bool{}
	for _, r := range pl.Releases {
		perPlatform[r.Platform]++
		if r.Changelog != "" {
			changelogs[r.Changelog] = true
		}
	}
	label := func(r webhookRelease) string {
		name := platformNames[r.Platform]
		if name == "" {
			name = r.Platform
		}
		if perPlatform[r.Platform] > 1 && r.Arch != "" {
			name += " " + r.Arch
		}
		return name
	}

	var b strings.Builder
	fmt.Fprintf(&b, "#### %s\n\n", title)
	if len(pl.Releases) == 0 {
		b.WriteString("这是一条测试消息，产品还没有已上架的版本。\n")
	}
	btns := make([]gin.H, 0, len(pl.Releases)+1)
	for _, r := range pl.Releases {
		version := r.Version
		if r.Build > 0 {
			version += fmt.Sprintf(" (%d)", r.Build)
		}
		action, link := "下载", r.DownloadURL
		if r.Platform == "ios" { // An IPA link does nothing on an iPhone; the page installs it.
			action, link = "安装", r.PageURL
		}
		// Text links also open where card buttons are blocked.
		fmt.Fprintf(&b, "- **%s** %s · [%s](%s)\n", label(r), version, action, link)
		btns = append(btns, gin.H{"title": label(r) + " " + action, "actionURL": dingTalkExternalURL(link)})
	}
	if len(changelogs) == 1 {
		for c := range changelogs {
			b.WriteString("\n**更新内容**\n\n" + dingTalkList(c))
		}
	} else if len(changelogs) > 1 {
		for _, r := range pl.Releases {
			if r.Changelog != "" {
				b.WriteString("\n**" + label(r) + " 更新内容**\n\n" + dingTalkList(r.Changelog))
			}
		}
	}
	btns = append(btns, gin.H{"title": "打开安装页", "actionURL": dingTalkExternalURL(pl.Product.URL)})
	orientation := "0" // vertical; two buttons fit side by side
	if len(btns) <= 2 {
		orientation = "1"
	}
	return gin.H{"msgtype": "actionCard", "actionCard": gin.H{"title": title, "text": b.String(), "btnOrientation": orientation, "btns": btns}}
}

// dingTalkDeviceCard asks an admin to register a tester's device with Apple.
func dingTalkDeviceCard(pl webhookPayload) gin.H {
	d := pl.Device
	title := pl.Product.Name + " 有新设备待登记"
	// The device reports its own name; keep it on one line of the card.
	name := strings.Join(strings.Fields(coalesceFirstNonEmpty(d.Name, d.Model, d.ID)), " ")
	var b strings.Builder
	fmt.Fprintf(&b, "#### %s\n\n- 设备：%s\n", title, name)
	if d.Model != "" && d.OSVersion != "" {
		fmt.Fprintf(&b, "- 型号：%s · iOS %s\n", d.Model, d.OSVersion)
	} else if d.Model != "" {
		fmt.Fprintf(&b, "- 型号：%s\n", d.Model)
	}
	fmt.Fprintf(&b, "\n请管理员在后台「设备与设置 → iOS 设备」点「登记 Apple」。开了服务端签名的平台会自动重签最新版本，其他平台需要重新上传。[去登记](%s)\n", d.AdminURL)
	return gin.H{"msgtype": "actionCard", "actionCard": gin.H{"title": title, "text": b.String(), "btnOrientation": "1",
		"btns": []gin.H{{"title": "去登记", "actionURL": dingTalkExternalURL(d.AdminURL)}}}}
}

// notifyPendingDevice tells the product's webhook, if any, that a tester
// registered a device an admin still has to register with Apple. It is a
// one-shot reminder, so a failure is logged and not retried.
func notifyPendingDevice(db *gorm.DB, cfg *config.Config, variantID string, dev store.IOSDevice) {
	ctx, err := loadVariantProductContext(db, variantID)
	if err != nil {
		log.Printf("[webhook] pending device: %v", err)
		return
	}
	var h store.ProductWebhook
	if err := db.Where("product_id = ?", ctx.Product.ID).Limit(1).Find(&h).Error; err != nil || h.ProductID == "" {
		if err != nil {
			log.Printf("[webhook] pending device: %v", err)
		}
		return
	}
	d := publicDomainsForRequest(db, cfg, nil)
	pl := webhookPayload{
		Event:    webhookEventDevice,
		Product:  webhookProduct{ID: ctx.Product.ID, Slug: ctx.Product.Slug, Name: ctx.Product.Name, URL: d.Primary + "/products/" + productPathKey(ctx.Product)},
		Releases: []webhookRelease{},
		Device:   &webhookDevice{ID: dev.ID, Name: dev.DeviceName, Model: dev.Model, OSVersion: dev.OSVersion, AdminURL: d.Primary + "/admin/#/devices"},
	}
	sendCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := sendWebhook(sendCtx, h, pl); err != nil {
		log.Printf("[webhook] product %s pending device: %v", h.ProductID, err)
	}
}

// dingTalkExternalURL wraps a link so DingTalk opens it in the system browser
// on desktop. DingTalk blocks card buttons that point straight at domains it
// has not approved.
func dingTalkExternalURL(link string) string {
	return "dingtalk://dingtalkclient/page/link?url=" + url.QueryEscape(link) + "&pc_slide=false"
}

// dingTalkList turns changelog lines into a markdown list, cut to webhookChangelogMax runes.
func dingTalkList(changelog string) string {
	if r := []rune(changelog); len(r) > webhookChangelogMax {
		changelog = string(r[:webhookChangelogMax]) + "…"
	}
	var b strings.Builder
	for _, line := range strings.Split(changelog, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•")); line != "" {
			b.WriteString("- " + line + "\n")
		}
	}
	return b.String()
}

// dingTalkSignedURL adds DingTalk's "加签" parameters: the base64 HMAC-SHA256
// of "<timestamp ms>\n<secret>" keyed by the secret.
func dingTalkSignedURL(raw, secret string, now time.Time) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("invalid webhook URL")
	}
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "\n" + secret))
	q := u.Query()
	q.Set("timestamp", ts)
	q.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// sendWebhook posts the payload. Errors never include the URL, which holds
// the bot's access token.
func sendWebhook(ctx context.Context, h store.ProductWebhook, pl webhookPayload) error {
	target, body := h.URL, []byte(nil)
	var err error
	if h.Kind == "dingtalk" {
		body, err = json.Marshal(dingTalkActionCard(pl))
		if err == nil && h.Secret != "" {
			target, err = dingTalkSignedURL(h.URL, h.Secret, time.Now())
		}
	} else {
		body, err = json.Marshal(pl)
	}
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid webhook URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Fenfa-Webhook")
	if h.Kind == "json" {
		req.Header.Set("X-Fenfa-Event", pl.Event)
		if h.Secret != "" {
			mac := hmac.New(sha256.New, []byte(h.Secret))
			mac.Write(body)
			req.Header.Set("X-Fenfa-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
	}
	resp, err := webhookHTTP.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("endpoint returned HTTP %d", resp.StatusCode)
	}
	if h.Kind == "dingtalk" {
		// DingTalk answers HTTP 200 even when it rejects the message.
		var r struct {
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		}
		if json.Unmarshal(data, &r) != nil {
			return errors.New("DingTalk returned an unreadable response")
		}
		if r.ErrCode != 0 {
			return fmt.Errorf("DingTalk error %d: %s", r.ErrCode, r.ErrMsg)
		}
	}
	return nil
}

type productWebhookView struct {
	Configured bool   `json:"configured"`
	Kind       string `json:"kind,omitempty"`
	Host       string `json:"host,omitempty"` // only the host: path and query may hold tokens
	SecretSet  bool   `json:"secret_set"`
}

func webhookView(h store.ProductWebhook) productWebhookView {
	host := ""
	if u, err := url.Parse(h.URL); err == nil {
		host = u.Host
	}
	return productWebhookView{Configured: true, Kind: h.Kind, Host: host, SecretSet: h.Secret != ""}
}

func AdminGetProductWebhook(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var h store.ProductWebhook
		if err := db.Where("product_id = ?", p.ID).First(&h).Error; err != nil {
			if isMissingRecord(err) {
				okJSON(c, http.StatusOK, productWebhookView{})
				return
			}
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, webhookView(h))
	}
}

// AdminPutProductWebhook creates or updates the product's webhook. An empty
// url or secret keeps the stored value. A new webhook starts announcing from
// now, not from the product's past releases.
func AdminPutProductWebhook(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var in struct {
			Kind   string `json:"kind"`
			URL    string `json:"url"`
			Secret string `json:"secret"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "invalid webhook payload")
			return
		}
		in.URL, in.Secret = strings.TrimSpace(in.URL), strings.TrimSpace(in.Secret)
		if in.Kind != "dingtalk" && in.Kind != "json" {
			errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "kind must be dingtalk or json")
			return
		}
		var h store.ProductWebhook
		err = db.Where("product_id = ?", p.ID).First(&h).Error
		if err != nil && !isMissingRecord(err) {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		if err != nil {
			if in.URL == "" {
				errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "webhook url is required")
				return
			}
			h = store.ProductWebhook{ProductID: p.ID, NotifiedAt: time.Now()}
		}
		if in.URL != "" {
			u, err := url.Parse(in.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				errJSON(c, http.StatusBadRequest, "INVALID_REQUEST", "webhook url must be an http or https address")
				return
			}
			h.URL = in.URL
		}
		if in.Secret != "" {
			h.Secret = in.Secret
		}
		h.Kind, h.UpdatedAt = in.Kind, time.Now()
		if err := db.Save(&h).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, webhookView(h))
	}
}

func AdminDeleteProductWebhook(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		if err := db.Where("product_id = ?", p.ID).Delete(&store.ProductWebhook{}).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		okJSON(c, http.StatusOK, productWebhookView{})
	}
}

// AdminTestProductWebhook sends the newest release of each published variant
// as a test message. It does not move the announcement cursor.
func AdminTestProductWebhook(db *gorm.DB, cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, err := findAdminProduct(db, c.Param("productID"))
		if err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "product not found")
			return
		}
		var h store.ProductWebhook
		if err := db.Where("product_id = ?", p.ID).First(&h).Error; err != nil {
			errJSON(c, http.StatusNotFound, "NOT_FOUND", "webhook not configured")
			return
		}
		var published []store.Variant
		if err := db.Where("product_id = ? AND published = ?", p.ID, true).Order("sort_order, created_at").Find(&published).Error; err != nil {
			errJSON(c, http.StatusInternalServerError, "DB", err.Error())
			return
		}
		variants := make(map[string]store.Variant, len(published))
		var rels []store.Release
		for _, v := range published {
			variants[v.ID] = v
			var r store.Release
			if err := db.Where("variant_id = ?", v.ID).Order("created_at desc").First(&r).Error; err == nil {
				rels = append(rels, r)
			} else if !isMissingRecord(err) {
				errJSON(c, http.StatusInternalServerError, "DB", err.Error())
				return
			}
		}
		if err := sendWebhook(c.Request.Context(), h, buildWebhookPayload(db, cfg, webhookEventTest, p, variants, rels)); err != nil {
			errJSON(c, http.StatusBadGateway, "WEBHOOK_FAILED", err.Error())
			return
		}
		okJSON(c, http.StatusOK, gin.H{"sent": true})
	}
}

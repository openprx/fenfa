package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

// TestWebhookNotifierBatchesAndSigns covers the quiet-period batching, the
// restart-safe cursor, retry on failure, and both payload signatures.
func TestWebhookNotifierBatchesAndSigns(t *testing.T) {
	db, err := store.OpenDB(filepath.Join(t.TempDir(), "fenfa.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://ota.example.com"

	var mu sync.Mutex
	var bodies []string
	status, dingErr := http.StatusOK, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Query().Get("access_token") == "tok" { // DingTalk
			ts, sign := r.URL.Query().Get("timestamp"), r.URL.Query().Get("sign")
			mac := hmac.New(sha256.New, []byte("SECding"))
			mac.Write([]byte(ts + "\n" + "SECding"))
			if sign != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
				t.Errorf("bad DingTalk sign %q", sign)
			}
			_, _ = fmt.Fprintf(w, `{"errcode":%d,"errmsg":"x"}`, dingErr)
		} else {
			mac := hmac.New(sha256.New, []byte("jsonsecret"))
			mac.Write(body)
			if got := r.Header.Get("X-Fenfa-Signature"); got != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
				t.Errorf("bad JSON signature %q", got)
			}
			w.WriteHeader(status)
		}
		bodies = append(bodies, string(body))
	}))
	defer srv.Close()

	base := time.Now().Add(-time.Hour)
	product := store.Product{ID: "prd_1", Slug: "islate", Name: "iSlate", Published: true}
	variants := []store.Variant{
		{ID: "var_ios", ProductID: "prd_1", Platform: "ios", Published: true},
		{ID: "var_and", ProductID: "prd_1", Platform: "android", Published: true},
		{ID: "var_win", ProductID: "prd_1", Platform: "windows", Published: false},
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&product).Error)
	must(db.Create(&variants).Error)
	// Variant.Published defaults to true in the schema, so a false literal is not inserted.
	must(db.Model(&store.Variant{}).Where("id = ?", "var_win").Update("published", false).Error)
	must(db.Create(&store.ProductWebhook{ProductID: "prd_1", Kind: "json", URL: srv.URL + "/hook", Secret: "jsonsecret", NotifiedAt: base}).Error)
	addRelease := func(id, variant string, at time.Duration) {
		must(db.Create(&store.Release{ID: id, VariantID: variant, Version: "0.2.0", Build: 65, Changelog: "- 修复同步\n- 新图标", CreatedAt: base.Add(at)}).Error)
	}
	addRelease("rel_a", "var_ios", time.Minute)
	addRelease("rel_b", "var_and", 2*time.Minute)
	addRelease("rel_c", "var_win", 150*time.Second)

	n := &webhookNotifier{db: db, cfg: cfg, retry: map[string]webhookRetry{}}
	ctx := context.Background()
	sent := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), bodies...) }
	reply := func(httpStatus, errcode int) { mu.Lock(); status, dingErr = httpStatus, errcode; mu.Unlock() }

	n.deliverPending(ctx, base.Add(3*time.Minute)) // newest upload is 30s old: still waiting
	if len(sent()) != 0 {
		t.Fatalf("sent during quiet period: %v", sent())
	}

	reply(http.StatusInternalServerError, 0)
	n.deliverPending(ctx, base.Add(5*time.Minute))
	if len(sent()) != 1 || n.retry["prd_1"].failures != 1 {
		t.Fatalf("expected one failed attempt, got %d bodies, retry %+v", len(sent()), n.retry["prd_1"])
	}
	n.deliverPending(ctx, base.Add(5*time.Minute+30*time.Second)) // backing off
	if len(sent()) != 1 {
		t.Fatal("retried before the backoff elapsed")
	}

	reply(http.StatusOK, 0)
	n.deliverPending(ctx, base.Add(7*time.Minute))
	got := sent()
	if len(got) != 2 {
		t.Fatalf("expected the retry to send, got %d bodies", len(got))
	}
	var pl webhookPayload
	must(json.Unmarshal([]byte(got[1]), &pl))
	if pl.Event != webhookEventRelease || len(pl.Releases) != 2 || pl.Releases[0].ID != "rel_a" || pl.Releases[1].ID != "rel_b" {
		t.Fatalf("unexpected batch: %+v", pl)
	}
	if pl.Releases[1].DownloadURL != "https://ota.example.com/d/rel_b" || pl.Product.URL != "https://ota.example.com/products/islate" {
		t.Fatalf("unexpected URLs: %+v", pl)
	}

	n.deliverPending(ctx, base.Add(10*time.Minute)) // cursor moved past the unpublished release too
	if len(sent()) != 2 {
		t.Fatal("announced the same releases twice")
	}

	// DingTalk: one release, signed URL, errcode checked.
	must(db.Model(&store.ProductWebhook{}).Where("product_id = ?", "prd_1").Updates(map[string]any{
		"kind": "dingtalk", "url": srv.URL + "/robot/send?access_token=tok", "secret": "SECding",
	}).Error)
	addRelease("rel_d", "var_ios", 11*time.Minute)
	reply(http.StatusOK, 310000)
	n.deliverPending(ctx, base.Add(14*time.Minute))
	if n.retry["prd_1"].failures != 1 {
		t.Fatalf("DingTalk errcode not treated as failure: %+v", n.retry["prd_1"])
	}
	reply(http.StatusOK, 0)
	n.deliverPending(ctx, base.Add(16*time.Minute))
	got = sent()
	if len(got) != 4 {
		t.Fatalf("expected DingTalk delivery, got %d bodies", len(got))
	}
	var msg struct {
		MsgType    string `json:"msgtype"`
		ActionCard struct {
			Title, Text, BtnOrientation string
			Btns                        []struct{ Title, ActionURL string }
		} `json:"actionCard"`
	}
	must(json.Unmarshal([]byte(got[3]), &msg))
	card := msg.ActionCard
	if msg.MsgType != "actionCard" || !strings.Contains(card.Title, "iSlate 新版本 0.2.0") ||
		!strings.Contains(card.Text, "- 修复同步\n- 新图标") || len(card.Btns) != 2 || card.BtnOrientation != "1" ||
		!strings.Contains(card.Text, "· [安装](https://ota.example.com/products/islate?r=rel_d&variant=var_ios)") ||
		card.Btns[0].Title != "iOS 安装" ||
		card.Btns[0].ActionURL != "dingtalk://dingtalkclient/page/link?url="+url.QueryEscape("https://ota.example.com/products/islate?r=rel_d&variant=var_ios")+"&pc_slide=false" ||
		card.Btns[1].Title != "打开安装页" ||
		card.Btns[1].ActionURL != "dingtalk://dingtalkclient/page/link?url=https%3A%2F%2Fota.example.com%2Fproducts%2Fislate&pc_slide=false" {
		t.Fatalf("unexpected DingTalk card: %+v", msg)
	}
	if _, failing := n.retry["prd_1"]; failing {
		t.Fatal("retry state not cleared after success")
	}
}

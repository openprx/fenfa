package handlers

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/lancache"
	"github.com/openprx/fenfa/internal/store"
)

func TestSharedLANCacheDownloadKeepsAuthorizationAndFallsBackToS3(t *testing.T) {
	db := openProductsAPITestDB(t)
	data := []byte("signed IPA")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	p := store.Product{ID: "prd_cache", Name: "App", Slug: "app", Published: true, AccessMode: accessPassword, AccessVersion: 1}
	v := store.Variant{ID: "var_cache", ProductID: p.ID, Published: true, Platform: "ios", Identifier: "com.example.app"}
	r := store.Release{ID: "rel_cache", VariantID: v.ID, FileExt: ".ipa", StoragePath: "s3://" + v.ID + "/signed.ipa", SHA256: digest, SizeBytes: int64(len(data))}
	for _, item := range []any{&p, &v, &r} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	settings := map[string]any{"s3_endpoint": "https://s3.example", "s3_bucket": "releases", "s3_access_key": "test", "s3_secret_key": "test"}
	if err := db.Model(&store.SystemSettings{}).Where("id = 'default'").Updates(settings).Error; err != nil {
		t.Fatal(err)
	}
	grantSecret, err := grantKey(db)
	if err != nil {
		t.Fatal(err)
	}
	grant := signGrant(grantSecret, accessGrant{ProductID: p.ID, Source: "p", Version: 1, Expires: time.Now().Add(time.Hour)})
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://fenfa.example"
	cfg.Server.PrivateS3 = true
	cfg.Server.LANCache = config.LANCache{
		Origin: "https://cache.example", OfficeNetworks: []string{"192.0.2.10/32", "198.51.100.20/32"},
		Key: make([]byte, 32),
	}
	g := gin.New()
	if err := g.SetTrustedProxies([]string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	g.GET("/d/:releaseID", Download(db, cfg))
	g.GET("/ios/:releaseID/manifest.plist", IOSManifest(db, cfg))
	g.GET(lancache.FeedPath, LANCacheReleases(db, cfg))
	request := func(target, ip, forwarded, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, cfg.GetPrimaryDomain()+target, nil)
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("X-Forwarded-For", forwarded)
		req.Header.Set("Authorization", auth)
		req.Header.Set("User-Agent", "iPhone")
		resp := httptest.NewRecorder()
		g.ServeHTTP(resp, req)
		return resp
	}
	const download = "/d/rel_cache"
	if resp := request(download+"?lan=probe", "127.0.0.1", "198.51.100.20", ""); resp.Code != http.StatusForbidden {
		t.Fatalf("probe without a grant returned %d", resp.Code)
	}
	if resp := request(withGrantParam(download+"?lan=probe", grant), "203.0.113.15", "198.51.100.20", ""); resp.Code != http.StatusNoContent {
		t.Fatalf("untrusted forwarded IP returned %d", resp.Code)
	}
	if resp := request(lancache.FeedPath, "127.0.0.1", "", ""); resp.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated release list returned %d", resp.Code)
	}
	if resp := request(lancache.FeedPath, "127.0.0.1", "", "Bearer "+lancache.FeedToken(cfg.Server.LANCache.Key)); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), digest) || !strings.Contains(resp.Body.String(), "X-Amz-Signature") {
		t.Fatalf("release list didn't contain the signed package: HTTP %d", resp.Code)
	}

	var candidate struct {
		Data struct {
			URL    string `json:"url"`
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	for _, ip := range []string{"192.0.2.10", "198.51.100.20"} {
		resp := request(withGrantParam(download+"?lan=probe", grant), "127.0.0.1", ip, "")
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &candidate) != nil || !strings.HasPrefix(candidate.Data.URL, cfg.Server.LANCache.Origin+"/files/"+digest) {
			t.Fatalf("office %s didn't receive the shared cache address: HTTP %d", ip, resp.Code)
		}
	}
	dir := t.TempDir()
	cache := lancache.Handler(dir, cfg.GetPrimaryDomain(), cfg.Server.LANCache.Key)
	probe := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodHead, candidate.Data.URL, nil)
		req.Header.Set("Origin", cfg.GetPrimaryDomain())
		resp := httptest.NewRecorder()
		cache.ServeHTTP(resp, req)
		return resp
	}
	if resp := probe(); resp.Code != http.StatusNotFound {
		t.Fatalf("a cache miss returned %d", resp.Code)
	}
	if err := os.WriteFile(filepath.Join(dir, digest), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if resp := probe(); resp.Code != http.StatusOK || resp.Header().Get("X-Fenfa-SHA256") != digest || resp.Header().Get("Access-Control-Allow-Origin") != cfg.GetPrimaryDomain() || resp.Body.Len() != 0 {
		t.Fatalf("unexpected cache probe: HTTP %d", resp.Code)
	}
	manifest := request(withGrantParam("/ios/rel_cache/manifest.plist?lan="+candidate.Data.Ticket, grant), "127.0.0.1", "198.51.100.20", "")
	if manifest.Code != http.StatusOK || !strings.Contains(manifest.Body.String(), download+"?lan="+candidate.Data.Ticket+"&amp;a=") {
		t.Fatalf("manifest did not pass the download choice and grant: HTTP %d", manifest.Code)
	}
	lanDownload := withGrantParam(download+"?lan="+candidate.Data.Ticket, grant)
	if resp := request(lanDownload, "127.0.0.1", "198.51.100.20", ""); resp.Code != http.StatusFound || resp.Header().Get("Location") != candidate.Data.URL {
		t.Fatalf("authorized iOS download missed the cache: HTTP %d", resp.Code)
	}
	get := httptest.NewRequest(http.MethodGet, candidate.Data.URL, nil)
	get.Header.Set("Range", "bytes=0-5")
	partial := httptest.NewRecorder()
	cache.ServeHTTP(partial, get)
	if partial.Code != http.StatusPartialContent || partial.Body.String() != "signed" {
		t.Fatalf("unexpected cached range: HTTP %d", partial.Code)
	}
	if err := db.Model(&r).Updates(map[string]any{"sha256": strings.Repeat("a", 64), "storage_path": "s3://" + v.ID + "/resigned.ipa"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{withGrantParam(download, grant), lanDownload} {
		resp := request(target, "127.0.0.1", "198.51.100.20", "")
		location, err := url.Parse(resp.Header().Get("Location"))
		if resp.Code != http.StatusFound || err != nil || location.Host != "s3.example" || location.Path != "/releases/var_cache/resigned.ipa" || location.Query().Get("X-Amz-Signature") == "" {
			t.Fatalf("public fallback or stale ticket did not use the latest S3 object: HTTP %d", resp.Code)
		}
	}
}

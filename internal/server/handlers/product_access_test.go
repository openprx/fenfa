package handlers

import (
	"encoding/json"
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
	"github.com/openprx/fenfa/internal/store"
)

func TestAccessGrantRejectsForgedExpiredAndRevoked(t *testing.T) {
	db := openProductsAPITestDB(t)
	key, err := grantKey(db)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := grantKey(db); string(again) != string(key) {
		t.Fatal("grant key must persist")
	}
	p := store.Product{ID: "prd_lock", Slug: "lock", Name: "Lock", Published: true, AccessMode: accessPassword, AccessVersion: 2}
	link := store.ShareLink{ID: "shl_a", ProductID: p.ID, Token: "tok", ExpiresAt: time.Now().Add(time.Hour)}
	for _, rec := range []any{&p, &link} {
		if err := db.Create(rec).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	pw := signGrant(key, accessGrant{ProductID: p.ID, Source: "p", Version: 2, Expires: now.Add(time.Hour)})
	if g, ok := parseGrant(key, pw, now); !ok {
		t.Fatal("valid grant rejected")
	} else if valid, _ := validGrant(db, p, g, now); !valid {
		t.Fatal("valid password grant not accepted")
	}
	for name, raw := range map[string]string{
		"tampered version": strings.Replace(pw, ".2.", ".3.", 1),
		"tampered product": strings.Replace(pw, "prd_lock", "prd_othr", 1),
		"other key":        signGrant([]byte("another key of thirty-two bytes!"), accessGrant{ProductID: p.ID, Source: "p", Version: 2, Expires: now.Add(time.Hour)}),
		"expired":          signGrant(key, accessGrant{ProductID: p.ID, Source: "p", Version: 2, Expires: now.Add(-time.Second)}),
		"garbage":          "not-a-grant",
	} {
		if _, ok := parseGrant(key, raw, now); ok {
			t.Errorf("%s: grant accepted", name)
		}
	}
	// A password change bumps the version and ends earlier password grants.
	old, _ := parseGrant(key, signGrant(key, accessGrant{ProductID: p.ID, Source: "p", Version: 1, Expires: now.Add(time.Hour)}), now)
	if valid, _ := validGrant(db, p, old, now); valid {
		t.Error("password grant from an older version accepted")
	}
	shared, _ := parseGrant(key, signGrant(key, accessGrant{ProductID: p.ID, Source: link.ID, Expires: now.Add(time.Hour)}), now)
	if valid, _ := validGrant(db, p, shared, now); !valid {
		t.Fatal("share link grant not accepted")
	}
	if err := db.Delete(&link).Error; err != nil {
		t.Fatal(err)
	}
	if valid, _ := validGrant(db, p, shared, now); valid {
		t.Error("grant from a revoked share link accepted")
	}
}

func TestLockedProductEnforcedOnPageFilesAndManifest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openProductsAPITestDB(t)
	file := filepath.Join(t.TempDir(), "app.ipa")
	if err := os.WriteFile(file, []byte("ipa"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := store.Product{ID: "prd_lock", Slug: "lock", Name: "Lock", Published: true}
	v := store.Variant{ID: "var_lock", ProductID: p.ID, Platform: "ios", Identifier: "com.example.lock", Published: true}
	r := store.Release{ID: "rel_lock", VariantID: v.ID, Version: "1.0", Build: 1, StoragePath: file, FileExt: ".ipa"}
	for _, rec := range []any{&p, &v, &r} {
		if err := db.Create(rec).Error; err != nil {
			t.Fatal(err)
		}
	}
	mode, password := accessPassword, "open sesame"
	if err := updateProductFields(db, &p, adminProductInput{AccessMode: &mode, Password: &password}); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	g := gin.New()
	g.GET("/api/products/:productID", ProductDetailJSON(db, cfg))
	g.POST("/api/products/:productID/unlock", ProductUnlock(db, cfg))
	g.GET("/d/:releaseID", Download(db, cfg))
	g.GET("/ios/:releaseID/manifest.plist", IOSManifest(db, cfg))
	do := func(method, target, body, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)")
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		return w
	}

	for _, target := range []string{"/api/products/lock", "/d/rel_lock", "/ios/rel_lock/manifest.plist", "/d/rel_lock?a=prd_lock.p.1.9999999999.forged"} {
		if w := do(http.MethodGet, target, "", ""); w.Code != http.StatusForbidden {
			t.Errorf("GET %s without access: got %d, want 403", target, w.Code)
		}
	}
	if w := do(http.MethodPost, "/api/products/lock/unlock", `{"password":"wrong"}`, ""); w.Code != http.StatusForbidden {
		t.Fatalf("wrong password: got %d", w.Code)
	}
	w := do(http.MethodPost, "/api/products/lock/unlock", `{"password":"open sesame"}`, "")
	cookies := w.Result().Cookies()
	if w.Code != http.StatusOK || len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("unlock: got %d cookies=%v", w.Code, cookies)
	}
	w = do(http.MethodGet, "/api/products/lock", "", cookies[0].Name+"="+cookies[0].Value)
	if w.Code != http.StatusOK {
		t.Fatalf("product with cookie: got %d %s", w.Code, w.Body.String())
	}
	var env struct {
		Data struct {
			Variants []struct {
				LatestRelease struct {
					Actions releaseActionLinks `json:"actions"`
				} `json:"latest_release"`
			} `json:"variants"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || len(env.Data.Variants) != 1 {
		t.Fatalf("decode: %v %s", err, w.Body.String())
	}
	actions := env.Data.Variants[0].LatestRelease.Actions
	dl, _ := url.Parse(actions.Download)
	mf, _ := url.Parse(actions.IOSManifest)
	if dl.Query().Get("a") == "" || mf.Query().Get("a") == "" {
		t.Fatalf("file links are not signed: %+v", actions)
	}
	// iOS fetches the manifest and IPA without cookies: the signed parameter must suffice.
	if w := do(http.MethodGet, dl.RequestURI(), "", ""); w.Code != http.StatusOK {
		t.Errorf("signed download without cookie: got %d", w.Code)
	}
	w = do(http.MethodGet, mf.RequestURI(), "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/d/rel_lock?a=") {
		t.Errorf("signed manifest: got %d %s", w.Code, w.Body.String())
	}
	// Changing the password ends the grant.
	password = "new secret"
	if err := updateProductFields(db, &p, adminProductInput{Password: &password}); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, dl.RequestURI(), "", ""); w.Code != http.StatusForbidden {
		t.Errorf("download after password change: got %d, want 403", w.Code)
	}
}

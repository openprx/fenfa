package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server"
	"github.com/openprx/fenfa/internal/store"
)

func newRouterContractEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := config.Default()
	cfg.Server.PrimaryDomain = "https://ota.example.com"
	cfg.Server.MCPEnabled = true
	cfg.Auth.AdminTokens = []string{"admin-secret"}
	cfg.Auth.UploadTokens = []string{"upload-secret"}

	g := gin.New()
	server.RegisterRoutes(g, db, cfg)
	return g
}

func materializeRoutePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ":") {
			parts[i] = "sample-id"
		}
	}
	return strings.Join(parts, "/")
}

func assertErrorEnvelope(t *testing.T, body []byte, wantCode string) {
	t.Helper()
	var env struct {
		OK    bool `json:"ok"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("expected JSON error envelope, got %q: %v", string(body), err)
	}
	if env.OK || env.Error == nil || env.Error.Code != wantCode || strings.TrimSpace(env.Error.Message) == "" {
		t.Fatalf("unexpected error envelope: %s (want code=%s)", string(body), wantCode)
	}
}

func TestRouterAuthBoundariesForAllRegisteredRoutes(t *testing.T) {
	g := newRouterContractEngine(t)

	for _, r := range g.Routes() {
		if r.Method == http.MethodOptions {
			continue
		}
		path := materializeRoutePath(r.Path)

		switch {
		case strings.HasPrefix(r.Path, "/admin/api/") || strings.HasPrefix(r.Path, "/admin/exports/"):
			// Admin routes must reject unauthenticated requests (401) and upload-only tokens (403).
			reqNoAuth := httptest.NewRequest(r.Method, path, nil)
			recNoAuth := httptest.NewRecorder()
			g.ServeHTTP(recNoAuth, reqNoAuth)
			if recNoAuth.Code != http.StatusUnauthorized {
				t.Errorf("%s %s without token: got %d, want 401", r.Method, r.Path, recNoAuth.Code)
			} else {
				assertErrorEnvelope(t, recNoAuth.Body.Bytes(), "UNAUTHORIZED")
			}

			reqUpload := httptest.NewRequest(r.Method, path, nil)
			reqUpload.Header.Set("X-Auth-Token", "upload-secret")
			recUpload := httptest.NewRecorder()
			g.ServeHTTP(recUpload, reqUpload)
			if recUpload.Code != http.StatusForbidden {
				t.Errorf("%s %s with upload token: got %d, want 403", r.Method, r.Path, recUpload.Code)
			} else {
				assertErrorEnvelope(t, recUpload.Body.Bytes(), "FORBIDDEN")
			}

		case r.Path == "/upload" || r.Path == "/smart-upload" || r.Path == "/api/whoami":
			reqNoAuth := httptest.NewRequest(r.Method, path, nil)
			recNoAuth := httptest.NewRecorder()
			g.ServeHTTP(recNoAuth, reqNoAuth)
			if recNoAuth.Code != http.StatusUnauthorized {
				t.Errorf("%s %s without token: got %d, want 401", r.Method, r.Path, recNoAuth.Code)
			} else {
				assertErrorEnvelope(t, recNoAuth.Body.Bytes(), "UNAUTHORIZED")
			}

			reqBad := httptest.NewRequest(r.Method, path, nil)
			reqBad.Header.Set("X-Auth-Token", "wrong-token")
			recBad := httptest.NewRecorder()
			g.ServeHTTP(recBad, reqBad)
			if recBad.Code != http.StatusForbidden {
				t.Errorf("%s %s with bad token: got %d, want 403", r.Method, r.Path, recBad.Code)
			} else {
				assertErrorEnvelope(t, recBad.Body.Bytes(), "FORBIDDEN")
			}

			// Upload token must pass auth middleware (status != 401/403).
			reqUpload := httptest.NewRequest(r.Method, path, nil)
			reqUpload.Header.Set("X-Auth-Token", "upload-secret")
			recUpload := httptest.NewRecorder()
			g.ServeHTTP(recUpload, reqUpload)
			if recUpload.Code == http.StatusUnauthorized || recUpload.Code == http.StatusForbidden {
				t.Errorf("%s %s rejected valid upload token with %d", r.Method, r.Path, recUpload.Code)
			}

		case r.Path == "/mcp":
			reqNoAuth := httptest.NewRequest(r.Method, "https://ota.example.com/mcp", nil)
			recNoAuth := httptest.NewRecorder()
			g.ServeHTTP(recNoAuth, reqNoAuth)
			if recNoAuth.Code != http.StatusUnauthorized {
				t.Errorf("%s /mcp without token: got %d, want 401", r.Method, recNoAuth.Code)
			}

			reqUpload := httptest.NewRequest(r.Method, "https://ota.example.com/mcp", nil)
			reqUpload.Header.Set("Authorization", "Bearer upload-secret")
			recUpload := httptest.NewRecorder()
			g.ServeHTTP(recUpload, reqUpload)
			if recUpload.Code != http.StatusForbidden {
				t.Errorf("%s /mcp with upload token: got %d, want 403", r.Method, recUpload.Code)
			}

			reqBadOrigin := httptest.NewRequest(r.Method, "https://ota.example.com/mcp", nil)
			reqBadOrigin.Header.Set("Origin", "https://evil.example.com")
			reqBadOrigin.Header.Set("Authorization", "Bearer admin-secret")
			recBadOrigin := httptest.NewRecorder()
			g.ServeHTTP(recBadOrigin, reqBadOrigin)
			if recBadOrigin.Code != http.StatusForbidden {
				t.Errorf("%s /mcp with untrusted origin: got %d, want 403", r.Method, recBadOrigin.Code)
			}

		default:
			// Public routes must not require auth tokens.
			req := httptest.NewRequest(r.Method, path, nil)
			rec := httptest.NewRecorder()
			g.ServeHTTP(rec, req)
			if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
				t.Errorf("public route %s %s unexpectedly returned %d", r.Method, r.Path, rec.Code)
			}
		}
	}
}

func TestRouterUsesActiveHandlersPackage(t *testing.T) {
	g := newRouterContractEngine(t)
	for _, r := range g.Routes() {
		if strings.Contains(r.Handler, "/internal/server.handle") {
			t.Errorf("route %s %s registers legacy handler %s instead of internal/server/handlers", r.Method, r.Path, r.Handler)
		}
	}
}

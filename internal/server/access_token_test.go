package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server"
	"github.com/openprx/fenfa/internal/store"
)

// TestPersonalTokensScopeRESTAndMCP checks that a personal token reaches only
// its granted products over REST and MCP, owns products it creates, and cannot
// use admin-only endpoints; and that MCP deletes require an exact confirmation.
func TestPersonalTokensScopeRESTAndMCP(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fenfa.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { sqlDB.Close() })
	if err := store.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	ts := httptest.NewUnstartedServer(router)
	t.Cleanup(ts.Close)
	cfg := config.Default()
	cfg.Auth.AdminTokens = []string{"test-admin"}
	cfg.Auth.UploadTokens = []string{"test-upload"}
	cfg.Server.MCPEnabled = true
	cfg.Server.PrimaryDomain = "http://" + ts.Listener.Addr().String()
	cfg.Server.SecondaryDomains = []string{"https://alt.example"}
	server.RegisterRoutes(router, db, cfg)
	ts.Start()

	rest := func(method, path, token, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Auth-Token", token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var env map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		data, _ := env["data"].(map[string]any)
		return w.Code, data
	}
	for _, slug := range []string{"mine", "theirs"} {
		if code, _ := rest(http.MethodPost, "/admin/api/products", "test-admin", `{"name":"`+slug+`","slug":"`+slug+`"}`); code != http.StatusCreated {
			t.Fatalf("create %s: HTTP %d", slug, code)
		}
	}

	// Token management is admin-only; the plaintext is returned once and only its hash is stored.
	if code, _ := rest(http.MethodPost, "/admin/api/tokens", "test-upload", `{"name":"x"}`); code != http.StatusForbidden {
		t.Fatalf("upload token managed tokens: HTTP %d", code)
	}
	if code, _ := rest(http.MethodPost, "/admin/api/tokens", "test-admin", `{"name":"Ann","product_ids":["missing"]}`); code != http.StatusBadRequest {
		t.Fatalf("unknown product accepted: HTTP %d", code)
	}
	code, data := rest(http.MethodPost, "/admin/api/tokens", "test-admin", `{"name":"Ann","product_ids":["mine"]}`)
	tok, _ := data["token"].(map[string]any)
	secret, _ := tok["token"].(string)
	if code != http.StatusCreated || !strings.HasPrefix(secret, "ffp_") {
		t.Fatalf("create token: HTTP %d %v", code, data)
	}
	var stored store.AccessToken
	if err := db.First(&stored).Error; err != nil || stored.TokenHash == secret || strings.Contains(stored.TokenHash, secret) {
		t.Fatalf("token stored in plaintext or missing: %+v err=%v", stored, err)
	}

	// REST: only granted products are visible; others look missing; admin-only routes are closed.
	if code, data := rest(http.MethodGet, "/admin/api/products", secret, ""); code != http.StatusOK || data["total"] != float64(1) {
		t.Fatalf("member product list: HTTP %d %v", code, data)
	}
	if code, _ := rest(http.MethodGet, "/admin/api/products/theirs", secret, ""); code != http.StatusNotFound {
		t.Fatalf("member read foreign product: HTTP %d", code)
	}
	if code, _ := rest(http.MethodDelete, "/admin/api/products/theirs", secret, ""); code != http.StatusNotFound {
		t.Fatalf("member deleted foreign product: HTTP %d", code)
	}
	for _, path := range []string{"/admin/api/settings", "/admin/api/ios_devices", "/admin/api/events", "/admin/api/tokens"} {
		if code, _ := rest(http.MethodGet, path, secret, ""); code != http.StatusForbidden {
			t.Fatalf("member reached admin-only %s: HTTP %d", path, code)
		}
	}
	if code, data := rest(http.MethodGet, "/api/whoami", secret, ""); code != http.StatusOK || data["scope"] != "member" || data["name"] != "Ann" {
		t.Fatalf("member whoami: HTTP %d %v", code, data)
	}
	if code, _ := rest(http.MethodPost, "/admin/api/products", secret, `{"name":"Fresh","slug":"fresh"}`); code != http.StatusCreated {
		t.Fatalf("member create product: HTTP %d", code)
	}
	if code, _ := rest(http.MethodGet, "/admin/api/products/fresh", secret, ""); code != http.StatusOK {
		t.Fatalf("member cannot read the product it created: HTTP %d", code)
	}

	// MCP as the personal token.
	connect := func(token string) *mcp.ClientSession {
		t.Helper()
		transport := &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", MaxRetries: -1, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			req := r.Clone(r.Context())
			req.Header.Set("Authorization", "Bearer "+token)
			return ts.Client().Transport.RoundTrip(req)
		})}}
		s, err := mcp.NewClient(&mcp.Implementation{Name: "fenfa-test", Version: "1"}, nil).Connect(t.Context(), transport, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	call := func(s *mcp.ClientSession, name string, args map[string]any) (bool, map[string]any) {
		t.Helper()
		res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return !res.IsError, out
	}
	member := connect(secret)
	tools, err := member.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if slices.Contains(names, "fenfa_list_events") || slices.Contains(names, "fenfa_list_devices") || !slices.Contains(names, "fenfa_delete_product") {
		t.Fatalf("member tool list: %v", names)
	}
	if ok, out := call(member, "fenfa_list_products", nil); !ok || out["total"] != float64(2) {
		t.Fatalf("member MCP list: %v", out)
	}
	if ok, _ := call(member, "fenfa_inspect_product", map[string]any{"product": "theirs"}); ok {
		t.Fatal("member inspected a foreign product over MCP")
	}
	if ok, out := call(member, "fenfa_create_product", map[string]any{"name": "Draft"}); !ok {
		t.Fatalf("member MCP create: %v", out)
	} else if ok, _ := call(member, "fenfa_inspect_product", map[string]any{"product": out["slug"]}); !ok {
		t.Fatal("member cannot inspect the product it created over MCP")
	}

	// Publishing needs an installable release; deletes need the exact ID as confirmation.
	if ok, _ := call(member, "fenfa_publish_product", map[string]any{"product": "mine"}); ok {
		t.Fatal("published a product without releases")
	}
	var mine store.Product
	db.First(&mine, "slug = ?", "mine")
	if ok, out := call(member, "fenfa_delete_product", map[string]any{"target": "mine", "confirm": "mine"}); ok {
		t.Fatalf("delete accepted a slug as confirmation: %v", out)
	}
	if ok, out := call(member, "fenfa_delete_product", map[string]any{"target": "mine", "confirm": mine.ID}); !ok || out["deleted"] != mine.ID {
		t.Fatalf("confirmed delete: %v", out)
	}
	var grants int64
	db.Model(&store.AccessTokenProduct{}).Where("product_id = ?", mine.ID).Count(&grants)
	if grants != 0 {
		t.Fatalf("token grants left after product delete: %d", grants)
	}

	// Admin MCP: extra tools, the skill resource, the workflow prompt, and a secondary-domain Host.
	admin := connect("test-admin")
	tools, _ = admin.ListTools(t.Context(), nil)
	names = names[:0]
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Contains(names, "fenfa_list_events") || !slices.Contains(names, "fenfa_list_devices") {
		t.Fatalf("admin tool list: %v", names)
	}
	if res, err := admin.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "fenfa://skill"}); err != nil || !strings.Contains(res.Contents[0].Text, "name: fenfa") {
		t.Fatalf("skill resource: %v", err)
	}
	if res, err := admin.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "fenfa_release_workflow", Arguments: map[string]string{"product": "orbit"}}); err != nil || len(res.Messages) != 1 {
		t.Fatalf("workflow prompt: %v", err)
	}
	for _, tc := range []struct {
		host string
		want int
	}{{"alt.example", http.StatusOK}, {"evil.example", http.StatusForbidden}} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Host = tc.host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer test-admin")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("Host %s: expected HTTP %d, got %d", tc.host, tc.want, w.Code)
		}
	}

	// Revoking the token closes REST and MCP at once.
	if code, _ := rest(http.MethodDelete, "/admin/api/tokens/"+stored.ID, "test-admin", ""); code != http.StatusOK {
		t.Fatalf("revoke: HTTP %d", code)
	}
	if code, _ := rest(http.MethodGet, "/admin/api/products", secret, ""); code != http.StatusForbidden {
		t.Fatalf("revoked token still works: HTTP %d", code)
	}
}

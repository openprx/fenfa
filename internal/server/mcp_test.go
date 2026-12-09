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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMCPProductWorkflow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "fenfa.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := store.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Auth.AdminTokens = []string{"test-admin"}
	cfg.Auth.UploadTokens = []string{"test-upload"}
	disabled := gin.New()
	server.RegisterRoutes(disabled, db, cfg)
	w := httptest.NewRecorder()
	disabled.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("MCP disabled by default: got HTTP %d", w.Code)
	}

	router := gin.New()
	ts := httptest.NewUnstartedServer(router)
	t.Cleanup(ts.Close)
	cfg.Server.MCPEnabled = true
	cfg.Server.PrimaryDomain = "http://" + ts.Listener.Addr().String()
	server.RegisterRoutes(router, db, cfg)
	ts.Start()
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "fenfa-test", Version: "1"}, nil)
	bearerTransport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		req := r.Clone(r.Context())
		req.Header.Set("Authorization", "Bearer test-admin")
		return ts.Client().Transport.RoundTrip(req)
	})
	transport := &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		MaxRetries: -1,
		HTTPClient: &http.Client{Transport: bearerTransport},
	}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	for _, name := range []string{"fenfa_create_product", "fenfa_ensure_variant", "fenfa_inspect_product", "fenfa_publish_product"} {
		if !slices.Contains(names, name) {
			t.Fatalf("missing MCP tool %s in %v", name, names)
		}
	}
	call := func(name string, args map[string]any, out any) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.IsError || result.StructuredContent == nil {
			t.Fatalf("%s: unexpected tool result %+v", name, result.Content)
		}
		data, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s result: %v", name, err)
		}
	}
	var draft struct {
		ID, Slug  string
		Published bool
	}
	call("fenfa_create_product", map[string]any{"name": "Orbit", "slug": "orbit"}, &draft)
	if draft.ID == "" || draft.Slug != "orbit" || draft.Published {
		t.Fatalf("unexpected draft: %+v", draft)
	}
	product := map[string]any{"product": draft.Slug}
	variant := map[string]any{"product": draft.ID, "platform": "macos", "arch": "arm64", "installer_type": "dmg"}
	var first, second struct {
		ID        string
		Published bool
	}
	call("fenfa_ensure_variant", variant, &first)
	call("fenfa_ensure_variant", variant, &second)
	if first.ID == "" || !first.Published || first != second {
		t.Fatalf("repeat ensure: %v then %v", first, second)
	}
	release := store.Release{ID: "rel_test", VariantID: first.ID, Version: "2.0", Build: 42}
	if err := db.Create(&release).Error; err != nil {
		t.Fatal(err)
	}
	var info struct {
		Variants []struct {
			ID       string
			Releases []struct {
				ID, Version string
				Build       int64
				DownloadURL string `json:"download_url"`
			}
		}
	}
	call("fenfa_inspect_product", product, &info)
	if len(info.Variants) != 1 || info.Variants[0].ID != first.ID || len(info.Variants[0].Releases) != 1 {
		t.Fatalf("wrong variant/release count: %+v", info)
	}
	receipt := info.Variants[0].Releases[0]
	if receipt.ID != release.ID || receipt.Version != release.Version || receipt.Build != release.Build || receipt.DownloadURL != ts.URL+"/d/"+release.ID {
		t.Fatalf("incorrect release details: %+v", receipt)
	}

	// An earlier authenticated client session must not authorize later HTTP requests.
	for _, tc := range []struct {
		name, token, origin string
		want                int
	}{
		{"missing token", "", "", http.StatusUnauthorized},
		{"upload scope", "test-upload", "", http.StatusForbidden},
		{"foreign origin", "test-admin", "https://other.invalid", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"fenfa_publish_product","arguments":{"product":"orbit"}}}`
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			req.Host = ts.Listener.Addr().String()
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("expected HTTP %d, got %d", tc.want, w.Code)
			}
		})
	}
	var state store.Product
	if err := db.First(&state, "id = ?", draft.ID).Error; err != nil || state.Published {
		t.Fatalf("draft state after rejected requests: published=%v, err=%v", state.Published, err)
	}
	var published struct {
		Published bool
		PageURL   string `json:"page_url"`
	}
	call("fenfa_publish_product", product, &published)
	if !published.Published || published.PageURL != ts.URL+"/products/orbit" {
		t.Fatalf("unexpected publication receipt: %+v", published)
	}
	if err := db.First(&state, "id = ?", draft.ID).Error; err != nil || !state.Published {
		t.Fatalf("published state not persisted: published=%v err=%v", state.Published, err)
	}
}

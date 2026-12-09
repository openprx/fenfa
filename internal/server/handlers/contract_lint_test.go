package handlers

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
)

// TestHandlersJSONEnvelopeStaticLint enforces the unified JSON response envelope across
// internal/server/handlers: every c.JSON(...) payload must carry `"ok": true|false`, and
// every `"ok": false` error payload must include `"error": {"code": ..., "message": ...}`.
func TestHandlersJSONEnvelopeStaticLint(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "JSON" || len(call.Args) != 2 {
				return true
			}
			pos := fset.Position(call.Pos())
			lit, ok := call.Args[1].(*ast.CompositeLit)
			if !ok {
				t.Errorf("%s: c.JSON payload should be an explicit gin.H envelope literal", pos)
				return true
			}
			keys := compositeLitKeys(lit)
			okExpr, hasOK := keys["ok"]
			if !hasOK {
				t.Errorf("%s: c.JSON payload missing \"ok\" key", pos)
				return true
			}
			ident, isIdent := okExpr.(*ast.Ident)
			if !isIdent || (ident.Name != "true" && ident.Name != "false") {
				t.Errorf("%s: c.JSON \"ok\" key must be boolean literal true or false", pos)
				return true
			}
			if ident.Name == "false" {
				errExpr, hasErr := keys["error"]
				if !hasErr {
					t.Errorf("%s: error response (ok=false) missing \"error\" object", pos)
					return true
				}
				errLit, ok := errExpr.(*ast.CompositeLit)
				if !ok {
					t.Errorf("%s: error response \"error\" field must be an explicit gin.H literal", pos)
					return true
				}
				errKeys := compositeLitKeys(errLit)
				if _, hasCode := errKeys["code"]; !hasCode {
					t.Errorf("%s: error object missing \"code\" key", pos)
				}
				if _, hasMsg := errKeys["message"]; !hasMsg {
					t.Errorf("%s: error object missing \"message\" key", pos)
				}
			}
			return true
		})
	}
}

func compositeLitKeys(lit *ast.CompositeLit) map[string]ast.Expr {
	out := make(map[string]ast.Expr, len(lit.Elts))
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		k, ok := kv.Key.(*ast.BasicLit)
		if !ok || k.Kind != token.STRING {
			continue
		}
		out[strings.Trim(k.Value, `"`)] = kv.Value
	}
	return out
}

func TestIDFormatsAndLocalUploadStorageLayout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	workDir := t.TempDir()
	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	db := openAdminProductsTestDB(t)
	product, err := createAdminProduct(db, adminProductInput{Name: "Contract App", Slug: "contract-app"}, true, "")
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	if !regexp.MustCompile(`^prd_[0-9a-f]{16}$`).MatchString(product.ID) {
		t.Fatalf("unexpected product ID format: %q", product.ID)
	}

	variant, err := createAdminVariant(db, product, adminVariantInput{
		Platform:      "macos",
		Arch:          "arm64",
		InstallerType: "dmg",
	}, true)
	if err != nil {
		t.Fatalf("create variant: %v", err)
	}
	if !regexp.MustCompile(`^var_[0-9a-f]{16}$`).MatchString(variant.ID) {
		t.Fatalf("unexpected variant ID format: %q", variant.ID)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("variant_id", variant.ID)
	_ = mw.WriteField("version", "1.0.0")
	_ = mw.WriteField("build", "7")
	part, err := mw.CreateFormFile("app_file", "ContractApp-1.0.0.dmg")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = part.Write([]byte("fake-dmg-payload"))
	_ = mw.Close()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/upload", &body)
	c.Request.Header.Set("Content-Type", mw.FormDataContentType())

	Upload(db, config.Default())(c)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		OK   bool `json:"ok"`
		Data struct {
			Release struct {
				ID string `json:"id"`
			} `json:"release"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	relID := resp.Data.Release.ID
	if !regexp.MustCompile(`^rel_[0-9a-f]{16}$`).MatchString(relID) {
		t.Fatalf("unexpected release ID format: %q", relID)
	}

	var rel store.Release
	if err := db.Where("id = ?", relID).First(&rel).Error; err != nil {
		t.Fatalf("load release: %v", err)
	}
	wantRelPath := filepath.ToSlash(filepath.Join("uploads", product.ID, variant.ID, relID, "app.dmg"))
	if rel.StoragePath != wantRelPath {
		t.Fatalf("storage_path = %q, want %q", rel.StoragePath, wantRelPath)
	}
	if _, err := os.Stat(filepath.FromSlash(wantRelPath)); err != nil {
		t.Fatalf("expected uploaded file at %s: %v", wantRelPath, err)
	}
	metaPath := filepath.Join("uploads", product.ID, variant.ID, relID, "meta.json")
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("expected meta.json at %s: %v", metaPath, err)
	}
}

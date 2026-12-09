package middleware

import (
	"math/rand"
	"testing"

	"github.com/openprx/fenfa/internal/config"
)

// Property (CE7): allowedScope fails closed for every scope outside {"admin", "upload"};
// RBAC lattice holds: admin >= upload > anonymous; matchAnyToken is exact for arbitrary tokens.
func TestPropertyAuthScopeFailClosedAndLattice(t *testing.T) {
	rng := rand.New(rand.NewSource(70007))
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_."
	randStr := func(minLen, maxLen int) string {
		n := minLen + rng.Intn(maxLen-minLen+1)
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return string(b)
	}

	cfg := config.Default()
	cfg.Auth.AdminTokens = []string{"adm-secret-01", "adm-secret-02", ""}
	cfg.Auth.UploadTokens = []string{"upl-secret-01", ""}

	// Empty token NEVER allowed under any scope
	for _, scope := range []string{"", "admin", "upload", "read", "ADMIN", "Upload"} {
		if allowedScope(cfg, scope, "") {
			t.Fatalf("empty token allowed for scope %q", scope)
		}
	}

	// Unknown scopes ALWAYS fail closed even for valid admin tokens
	unknownScopes := []string{"", "ADMIN", "Upload", "read", "write", "viewer", "*", "admin ", " admin", "mcp"}
	for i := 0; i < 150; i++ {
		s := randStr(1, 16)
		if s != "admin" && s != "upload" {
			unknownScopes = append(unknownScopes, s)
		}
	}
	for _, scope := range unknownScopes {
		for _, tok := range []string{"adm-secret-01", "upl-secret-01", "random-tok"} {
			if allowedScope(cfg, scope, tok) {
				t.Fatalf("CE7 regression: unknown scope %q accepted token %q", scope, tok)
			}
		}
	}

	// Lattice property: admin token satisfies both admin and upload; upload token satisfies upload only;
	// random non-matching tokens satisfy neither.
	if !allowedScope(cfg, "admin", "adm-secret-01") || !allowedScope(cfg, "upload", "adm-secret-01") {
		t.Fatalf("admin token must satisfy admin and upload")
	}
	if allowedScope(cfg, "admin", "upl-secret-01") || !allowedScope(cfg, "upload", "upl-secret-01") {
		t.Fatalf("upload token must satisfy upload only")
	}
	for i := 0; i < 300; i++ {
		tok := randStr(1, 32)
		if tok == "adm-secret-01" || tok == "adm-secret-02" || tok == "upl-secret-01" {
			continue
		}
		if allowedScope(cfg, "admin", tok) || allowedScope(cfg, "upload", tok) || TokenScopes(cfg, tok) != nil {
			t.Fatalf("random token %q unexpectedly authorized", tok)
		}
	}
}

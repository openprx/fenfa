package middleware

import (
	"math/rand"
	"testing"

	"github.com/openprx/fenfa/internal/config"
)

// Property: only configured admin tokens authenticate as admin; empty and
// arbitrary tokens never do, and matchAnyToken is exact.
func TestPropertyAdminTokenMatchIsExact(t *testing.T) {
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

	if matchAnyToken(cfg.Auth.AdminTokens, "") {
		t.Fatal("empty token matched")
	}
	for _, tok := range []string{"adm-secret-01", "adm-secret-02"} {
		if p, err := Authenticate(cfg, nil, tok); err != nil || p == nil || !p.Admin {
			t.Fatalf("admin token %q not accepted: %+v %v", tok, p, err)
		}
	}
	for i := 0; i < 300; i++ {
		tok := randStr(1, 32)
		if tok == "adm-secret-01" || tok == "adm-secret-02" {
			continue
		}
		if p, err := Authenticate(cfg, nil, tok); err != nil || p != nil {
			t.Fatalf("random token %q unexpectedly authorized: %+v %v", tok, p, err)
		}
	}
}

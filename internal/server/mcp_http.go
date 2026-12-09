package server

import (
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server/handlers"
	"github.com/openprx/fenfa/internal/server/middleware"
	"gorm.io/gorm"
)

func mcpHTTPHandler(db *gorm.DB, cfg *config.Config) http.Handler {
	srv := handlers.NewMCPServer(db, cfg)
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		MaxRequestBodyBytes:        1 << 20,
		DisableLocalhostProtection: true,
	})
	primary, _ := url.Parse(cfg.GetPrimaryDomain())
	origin := primary.Scheme + "://" + primary.Host
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostname := (&url.URL{Host: r.Host}).Hostname()
		if !strings.EqualFold(r.Host, primary.Host) && !strings.EqualFold(hostname, "localhost") && !net.ParseIP(hostname).IsLoopback() {
			http.Error(w, "untrusted MCP host", http.StatusForbidden)
			return
		}
		if vals := r.Header.Values("Origin"); len(vals) != 0 && (len(vals) != 1 || !strings.EqualFold(vals[0], origin)) {
			http.Error(w, "untrusted MCP origin", http.StatusForbidden)
			return
		}
		auth, legacy := r.Header.Values("Authorization"), r.Header.Values("X-Auth-Token")
		if len(auth)+len(legacy) > 1 {
			http.Error(w, "use one authentication header", http.StatusBadRequest)
			return
		}
		var token string
		if len(legacy) == 1 {
			token = legacy[0]
		} else if len(auth) == 1 {
			if scheme, val, _ := strings.Cut(auth[0], " "); strings.EqualFold(scheme, "Bearer") {
				token = strings.TrimSpace(val)
			}
		}
		scopes := middleware.TokenScopes(cfg, token)
		if len(scopes) == 0 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="fenfa"`)
			http.Error(w, "valid Fenfa credentials required", http.StatusUnauthorized)
			return
		}
		if !slices.Contains(scopes, "admin") {
			http.Error(w, "admin scope required", http.StatusForbidden)
			return
		}
		transport.ServeHTTP(w, r)
	})
}

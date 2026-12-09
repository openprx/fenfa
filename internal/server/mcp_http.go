package server

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server/handlers"
	"github.com/openprx/fenfa/internal/server/middleware"
	"gorm.io/gorm"
)

type principalKey struct{}

// mcpHTTPHandler serves MCP to configured admin tokens and personal tokens.
// Requests must target the primary domain, a configured secondary domain, or
// loopback; reverse proxies must forward the original Host header.
func mcpHTTPHandler(db *gorm.DB, cfg *config.Config) http.Handler {
	adminSrv := handlers.NewMCPServer(db, cfg, &middleware.Principal{Admin: true, Upload: true})
	transport := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		p := r.Context().Value(principalKey{}).(*middleware.Principal)
		if p.Admin {
			return adminSrv
		}
		return handlers.NewMCPServer(db, cfg, p)
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		MaxRequestBodyBytes:        1 << 20,
		DisableLocalhostProtection: true,
	})
	hosts, origins := map[string]bool{}, map[string]bool{}
	for _, raw := range append([]string{cfg.GetPrimaryDomain()}, cfg.GetSecondaryDomains()...) {
		if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			hosts[strings.ToLower(u.Host)] = true
			origins[strings.ToLower(u.Scheme+"://"+u.Host)] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostname := (&url.URL{Host: r.Host}).Hostname()
		if !hosts[strings.ToLower(r.Host)] && !strings.EqualFold(hostname, "localhost") && !net.ParseIP(hostname).IsLoopback() {
			http.Error(w, "untrusted MCP host: send requests to server.primary_domain or a secondary domain, and make reverse proxies forward the original Host header", http.StatusForbidden)
			return
		}
		if vals := r.Header.Values("Origin"); len(vals) != 0 && (len(vals) != 1 || !origins[strings.ToLower(vals[0])]) {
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
		p, err := middleware.Authenticate(cfg, db, token)
		if err != nil {
			http.Error(w, "failed to verify credentials", http.StatusInternalServerError)
			return
		}
		if p == nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="fenfa"`)
			http.Error(w, "valid Fenfa credentials required", http.StatusUnauthorized)
			return
		}
		if p.Scope() == "upload" {
			http.Error(w, "admin or personal access token required", http.StatusForbidden)
			return
		}
		transport.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	})
}

package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/lancache"
)

func runCache(args []string) error {
	fs := flag.NewFlagSet("cache", flag.ExitOnError)
	origin := fs.String("origin", "", "public Fenfa HTTPS origin")
	listen := fs.String("listen", "127.0.0.1:8081", "HTTP listen address behind Caddy")
	dir := fs.String("dir", "/data/lan-cache", "dedicated cache directory")
	_ = fs.Parse(args)
	if fs.NArg() != 0 || !config.IsHTTPSOrigin(*origin) {
		return fmt.Errorf("cache requires --origin with a public Fenfa HTTPS origin")
	}
	key, err := config.LANCacheKey()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go lancache.RunSync(ctx, *dir, *origin, key)
	server := &http.Server{Addr: *listen, Handler: lancache.Handler(*dir, *origin, key), ReadHeaderTimeout: 5 * time.Second}
	return server.ListenAndServe()
}

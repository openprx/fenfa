package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server"
	"github.com/openprx/fenfa/internal/server/handlers"
	"github.com/openprx/fenfa/internal/store"
	"github.com/openprx/fenfa/internal/web"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "-v" || args[0] == "--version") {
		fmt.Printf("fenfa-server %s (%s)\n", version, commit)
		return
	}
	if len(args) > 0 && args[0] == "cache" {
		log.Fatal(runCache(args[1:]))
	}

	fs := flag.NewFlagSet("fenfa-server", flag.ExitOnError)
	var cfgPath string
	fs.Func("config", "server configuration file (default: config.json if present)", func(p string) error {
		if p == "" {
			return fmt.Errorf("configuration path cannot be empty")
		}
		cfgPath = p
		return nil
	})
	port := fs.String("port", "", "override listen port")
	dataDir := fs.String("data-dir", "", "override data directory")
	dbPath := fs.String("db-path", "", "override SQLite database path")
	_ = fs.Parse(args)
	if fs.NArg() != 0 {
		fs.Usage()
		os.Exit(2)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	if *port != "" {
		cfg.Server.Port = *port
	}
	if *dataDir != "" {
		cfg.Server.DataDir, cfg.Server.DBPath = *dataDir, ""
	}
	if *dbPath != "" {
		cfg.Server.DBPath = *dbPath
	}
	if err := os.MkdirAll(cfg.Server.DataDir, 0o755); err != nil {
		log.Fatalf("mkdir data dir: %v", err)
	}
	if cfg.Server.DBPath == "" {
		cfg.Server.DBPath = filepath.Join(cfg.Server.DataDir, "fenfa.db")
	}
	db, err := store.OpenDB(cfg.Server.DBPath)
	if err != nil {
		log.Fatalf("open db failed: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		log.Fatalf("migrate failed: %v", err)
	}

	g := gin.New()
	g.Use(gin.LoggerWithConfig(gin.LoggerConfig{SkipQueryString: true}), gin.Recovery())
	if cfg.Server.LANCache.Origin != "" {
		if err := g.SetTrustedProxies(cfg.Server.LANCache.TrustedProxies); err != nil {
			log.Fatalf("configure LAN cache trusted proxies: %v", err)
		}
	}
	g.StaticFS("/static/front", http.FS(web.Front()))
	g.StaticFS("/static/admin", http.FS(web.Admin()))
	server.RegisterRoutes(g, db, cfg)
	go handlers.RunWebhookNotifier(db, cfg)
	go handlers.RunBackupScheduler(db)

	if cfg.Server.Port == "" {
		cfg.Server.Port = "8000"
	}
	log.Printf("fenfa-server %s (%s) listening on :%s", version, commit, cfg.Server.Port)
	log.Fatal(g.Run(":" + cfg.Server.Port))
}

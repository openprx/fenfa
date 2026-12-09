package main

import (
	"flag"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server"
	"github.com/openprx/fenfa/internal/store"
	"github.com/openprx/fenfa/internal/web"
)

var (
	version = "dev"
	commit  = "none"
)

func main() {
	args := os.Args[1:]
	// Existing container configurations may explicitly pass "serve".
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "-v" || args[0] == "--version") {
		fmt.Printf("fenfa-server %s (%s)\n", version, commit)
		return
	}

	fs := flag.NewFlagSet("fenfa-server", flag.ExitOnError)
	var cfgPath string
	fs.Func("config", "server configuration file (default: config.json if present)", func(path string) error {
		if path == "" {
			return fmt.Errorf("configuration path cannot be empty")
		}
		cfgPath = path
		return nil
	})
	port := fs.String("port", "", "override listen port")
	dataDir := fs.String("data-dir", "", "override data directory")
	dbPath := fs.String("db-path", "", "override SQLite database path")
	fs.Parse(args)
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
		cfg.Server.DataDir = *dataDir
		cfg.Server.DBPath = ""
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

	db, err := gorm.Open(sqlite.Open(cfg.Server.DBPath), &gorm.Config{})
	if err != nil {
		log.Fatalf("open db failed: %v", err)
	}
	if err := store.AutoMigrate(db); err != nil {
		log.Fatalf("migrate failed: %v", err)
	}

	g := gin.Default()
	tmpl := template.Must(template.ParseFS(web.Templates(), "*.html"))
	g.SetHTMLTemplate(tmpl)

	g.StaticFS("/static/front", http.FS(web.Front()))
	g.StaticFS("/static/admin", http.FS(web.Admin()))

	server.RegisterRoutes(g, db, cfg)

	if cfg.Server.Port == "" {
		cfg.Server.Port = "8000"
	}
	log.Printf("fenfa-server %s (%s) listening on :%s", version, commit, cfg.Server.Port)
	if err := g.Run(":" + cfg.Server.Port); err != nil {
		log.Fatal(err)
	}
}

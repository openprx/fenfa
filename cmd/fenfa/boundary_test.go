package main

import (
	"go/build"
	"strings"
	"testing"
)

// TestClientPureGoBoundary enforces that cmd/fenfa remains pure Go and never pulls in
// embedded web assets, server handlers, or SQLite/CGO packages.
func TestClientPureGoBoundary(t *testing.T) {
	forbidden := []string{
		"github.com/openprx/fenfa/internal/web",
		"github.com/openprx/fenfa/internal/server",
		"github.com/openprx/fenfa/internal/store",
		"gorm.io/gorm",
		"gorm.io/driver/sqlite",
		"github.com/mattn/go-sqlite3",
	}

	ctx := build.Default
	ctx.CgoEnabled = false

	visited := map[string]bool{}
	var walk func(importPath string)
	walk = func(importPath string) {
		if visited[importPath] {
			return
		}
		visited[importPath] = true
		for _, bad := range forbidden {
			if importPath == bad || strings.HasPrefix(importPath, bad+"/") {
				t.Errorf("cmd/fenfa transitively imports forbidden server/CGO package %q", importPath)
			}
		}
		// Only recurse into module packages to keep the check fast and self-contained.
		if !strings.HasPrefix(importPath, "github.com/openprx/fenfa") {
			return
		}
		pkg, err := ctx.Import(importPath, ".", 0)
		if err != nil {
			t.Fatalf("import %q with CGO_ENABLED=0: %v", importPath, err)
		}
		for _, imp := range pkg.Imports {
			walk(imp)
		}
	}

	walk("github.com/openprx/fenfa/cmd/fenfa")
}

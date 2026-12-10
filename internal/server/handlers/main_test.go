package handlers

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain puts a stand-in rcodesign on PATH that finds a notarization ticket
// for every package, so macOS uploads in tests do not need Apple.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fenfa-test-bin-")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rcodesign"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		panic(err)
	}
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

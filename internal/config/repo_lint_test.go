package config

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

// TestGoFmtClean prevents gofmt drift across the repository, which repeatedly tripped
// automated edits during ablation runs.
func TestGoFmtClean(t *testing.T) {
	root := repoRoot(t)
	for _, dir := range []string{"cmd", "internal", "skills"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			formatted, err := format.Source(src)
			if err != nil {
				t.Errorf("gofmt parse error in %s: %v", path, err)
				return nil
			}
			if !bytes.Equal(src, formatted) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("file is not gofmt-formatted: %s", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}

// TestMarkdownLinksAndDocPathsValid enforces that relative markdown links and local
// docs/ references never point to missing or deleted files.
func TestMarkdownLinksAndDocPathsValid(t *testing.T) {
	root := repoRoot(t)
	linkRe := regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)
	docPathRe := regexp.MustCompile("`((?:docs|skills)/[A-Za-z0-9_./-]+)`")

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relFile, _ := filepath.Rel(root, path)
		baseDir := filepath.Dir(path)
		content := string(data)

		for _, m := range linkRe.FindAllStringSubmatch(content, -1) {
			target := strings.TrimSpace(m[1])
			if target == "" || strings.HasPrefix(target, "#") ||
				strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "mailto:") {
				continue
			}
			if idx := strings.Index(target, "#"); idx >= 0 {
				target = target[:idx]
			}
			resolved := filepath.Join(baseDir, filepath.FromSlash(target))
			if _, statErr := os.Stat(resolved); statErr != nil {
				t.Errorf("%s: broken relative markdown link %q", relFile, m[1])
			}
		}

		for _, m := range docPathRe.FindAllStringSubmatch(content, -1) {
			candidate := strings.TrimSuffix(m[1], "/")
			resolved := filepath.Join(root, filepath.FromSlash(candidate))
			if _, statErr := os.Stat(resolved); statErr != nil {
				t.Errorf("%s: stale path reference %q does not exist", relFile, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk markdown files: %v", err)
	}
}

// TestRootAgentInstructionsConcise guards against root CLAUDE.md instruction bloat
// based on the blind ablation findings (minimal root instructions outperformed bloated docs).
func TestRootAgentInstructionsConcise(t *testing.T) {
	info, err := os.Stat(filepath.Join(repoRoot(t), "CLAUDE.md"))
	if err != nil {
		t.Fatalf("stat CLAUDE.md: %v", err)
	}
	const maxBytes = 512
	if info.Size() > maxBytes {
		t.Fatalf("CLAUDE.md is %d bytes (max %d); encode rules as tests/lint instead of prose", info.Size(), maxBytes)
	}
}

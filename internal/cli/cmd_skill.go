package cli

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/openprx/fenfa/skills"
)

func (a *App) runSkill(args []string) error {
	return a.dispatch(args, "skill", "fenfa skill <print|install> [flags]", map[string]func([]string) error{
		"print": a.runSkillPrint, "show": a.runSkillPrint, "install": a.runSkillInstall,
	})
}

func (a *App) runSkillPrint(args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa skill print [--file SKILL.md]")
		return nil
	}
	fsFlags := flag.NewFlagSet("skill print", flag.ContinueOnError)
	rel := fsFlags.String("file", "SKILL.md", "")
	if _, err := parseFlagsInterspersed(fsFlags, args); err != nil {
		return err
	}
	clean := filepath.ToSlash(filepath.Clean(*rel))
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return &UsageError{Code: "INVALID_PATH", Message: "invalid relative skill file path"}
	}
	data, err := fs.ReadFile(skills.FS, "fenfa/"+clean)
	if err != nil {
		return &UsageError{Code: "SKILL_FILE_NOT_FOUND", Message: fmt.Sprintf("embedded skill file %q not found", clean)}
	}
	return a.emit(map[string]any{"file": clean, "content": string(data)}, "%s", data)
}

func (a *App) runSkillInstall(args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa skill install [--target agents|claude|codex|cursor] [--dir <path>] [--force]")
		return nil
	}
	fsFlags := flag.NewFlagSet("skill install", flag.ContinueOnError)
	target, dir, force := fsFlags.String("target", "agents", ""), fsFlags.String("dir", "", ""), fsFlags.Bool("force", false, "")
	if _, err := parseFlagsInterspersed(fsFlags, args); err != nil {
		return err
	}
	destDir := strings.TrimSpace(*dir)
	if destDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("resolve home directory: %w", err)
		}
		sub, ok := map[string]string{"agents": ".agents", "claude": ".claude", "codex": ".codex", "cursor": ".cursor"}[strings.ToLower(strings.TrimSpace(*target))]
		if !ok {
			return &UsageError{Code: "INVALID_TARGET", Message: fmt.Sprintf("unknown --target %q", *target)}
		}
		destDir = filepath.Join(home, sub, "skills", "fenfa")
	}
	if _, err := os.Stat(filepath.Join(destDir, "SKILL.md")); err == nil && !*force {
		return &UsageError{Code: "ALREADY_EXISTS", Message: fmt.Sprintf("skill already installed at %s (pass --force to overwrite)", destDir)}
	}
	var written []string
	err := fs.WalkDir(skills.FS, "fenfa", func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, "fenfa"), "/")
		if rel == "" || d.IsDir() {
			return os.MkdirAll(filepath.Join(destDir, filepath.FromSlash(rel)), 0o755)
		}
		content, err := fs.ReadFile(skills.FS, p)
		if err != nil {
			return err
		}
		out := filepath.Join(destDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, content, 0o644); err != nil {
			return err
		}
		written = append(written, out)
		return nil
	})
	if err != nil {
		return fmt.Errorf("install skill: %w", err)
	}
	return a.emit(map[string]any{"installed_dir": destDir, "files": written}, "Installed Fenfa skill to %s (%d files)\n", destDir, len(written))
}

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
	if len(args) == 0 {
		a.printSkillHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "print", "show":
		return a.runSkillPrint(rest)
	case "install":
		return a.runSkillInstall(rest)
	default:
		if a.Global.Help {
			a.printSkillHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown skill subcommand %q", sub)}
	}
}

func (a *App) printSkillHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa skill <subcommand> [flags]

Inspect or install the embedded Fenfa Agent Skill (SKILL.md + references).

Subcommands:
  print     Output the embedded SKILL.md (or reference doc) to stdout
  install   Install the Fenfa skill folder for Claude Code, Codex, or a custom Agent directory
`)
}

func (a *App) runSkillPrint(args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa skill print [--file SKILL.md|references/cli-reference.md]
`)
		return nil
	}
	fsFlags := flag.NewFlagSet("skill print", flag.ContinueOnError)
	rel := fsFlags.String("file", "SKILL.md", "relative file inside skills/fenfa/")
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
	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"file":    clean,
			"content": string(data),
		})
		return nil
	}
	_, _ = a.Stdout.Write(data)
	return nil
}

func (a *App) runSkillInstall(args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa skill install [--target agents|claude|codex|cursor] [--dir <path>] [--force]

Installs the embedded Fenfa skill directory (SKILL.md + references/) into an Agent's skills directory.

Targets:
  agents    ~/.agents/skills/fenfa  (default; cross-agent standard)
  claude    ~/.claude/skills/fenfa
  codex     ~/.codex/skills/fenfa
  cursor    ~/.cursor/skills/fenfa

Flags:
  --target <name>   Preset agent skills directory (default: agents)
  --dir <path>      Explicit destination directory (overrides --target)
  --force           Overwrite existing files if destination already exists
`)
		return nil
	}
	fsFlags := flag.NewFlagSet("skill install", flag.ContinueOnError)
	target := fsFlags.String("target", "agents", "target preset: agents|claude|codex|cursor")
	dir := fsFlags.String("dir", "", "explicit destination directory")
	force := fsFlags.Bool("force", false, "overwrite existing skill files")
	if _, err := parseFlagsInterspersed(fsFlags, args); err != nil {
		return err
	}

	destDir := strings.TrimSpace(*dir)
	if destDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("resolve home directory: %w", err)
		}
		switch strings.ToLower(strings.TrimSpace(*target)) {
		case "agents":
			destDir = filepath.Join(home, ".agents", "skills", "fenfa")
		case "claude":
			destDir = filepath.Join(home, ".claude", "skills", "fenfa")
		case "codex":
			destDir = filepath.Join(home, ".codex", "skills", "fenfa")
		case "cursor":
			destDir = filepath.Join(home, ".cursor", "skills", "fenfa")
		default:
			return &UsageError{Code: "INVALID_TARGET", Message: fmt.Sprintf("unknown --target %q (use agents, claude, codex, cursor, or --dir)", *target)}
		}
	}

	if _, err := os.Stat(filepath.Join(destDir, "SKILL.md")); err == nil && !*force {
		return &UsageError{
			Code:    "ALREADY_EXISTS",
			Message: fmt.Sprintf("skill already installed at %s (pass --force to overwrite)", destDir),
		}
	}

	written := make([]string, 0)
	err := fs.WalkDir(skills.FS, "fenfa", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel := strings.TrimPrefix(path, "fenfa")
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			return os.MkdirAll(destDir, 0o755)
		}
		outPath := filepath.Join(destDir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(outPath, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		content, err := fs.ReadFile(skills.FS, path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(outPath, content, 0o644); err != nil {
			return err
		}
		written = append(written, outPath)
		return nil
	})
	if err != nil {
		return fmt.Errorf("install skill: %w", err)
	}

	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"installed_dir": destDir,
			"files":         written,
		})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Installed Fenfa skill to %s (%d files)\n", destDir, len(written))
	return nil
}

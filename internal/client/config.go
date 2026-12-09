package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Profile struct {
	Server       string `json:"server"`
	Token        string `json:"token,omitempty"`
	UploadServer string `json:"upload_server,omitempty"`
}
type ConfigFile struct {
	ActiveProfile string             `json:"active_profile,omitempty"`
	Profiles      map[string]Profile `json:"profiles"`
}
type ResolveOptions struct {
	ConfigPath, Profile, Server, Token, UploadServer string
}
type ResolvedConfig struct {
	ConfigPath   string `json:"config_path"`
	Profile      string `json:"profile"`
	Server       string `json:"server"`
	ServerSource string `json:"server_source"`
	Token        string `json:"-"`
	TokenSet     bool   `json:"token_set"`
	TokenSource  string `json:"token_source"`
	UploadServer string `json:"upload_server,omitempty"`
}

func DefaultConfigPath() (string, error) {
	if p := strings.TrimSpace(os.Getenv("FENFA_CONFIG")); p != "" {
		return p, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "fenfa", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "fenfa", "config.json"), nil
}

func resolvePath(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return DefaultConfigPath()
}

func LoadConfig(path string) (*ConfigFile, error) {
	p, err := resolvePath(path)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &ConfigFile{ActiveProfile: "default", Profiles: map[string]Profile{}}, nil
		}
		return nil, fmt.Errorf("read config %s: %w", p, err)
	}
	var cfg ConfigFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", p, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	if cfg.ActiveProfile == "" {
		cfg.ActiveProfile = "default"
	}
	return &cfg, nil
}

func SaveConfig(path string, cfg *ConfigFile) error {
	p, err := resolvePath(path)
	if err != nil {
		return err
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	if cfg.ActiveProfile == "" {
		cfg.ActiveProfile = "default"
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod config: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

func NormalizeServerURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		if strings.HasPrefix(u, "localhost") || strings.HasPrefix(u, "127.0.0.1") || strings.HasPrefix(u, "[::1]") {
			u = "http://" + u
		} else {
			u = "https://" + u
		}
	}
	return strings.TrimRight(u, "/")
}

func firstSourced(cands ...[2]string) (string, string) {
	for _, c := range cands {
		if v := strings.TrimSpace(c[0]); v != "" {
			return v, c[1]
		}
	}
	return "", "unset"
}

func Resolve(opts ResolveOptions) (*ResolvedConfig, error) {
	cfgPath, err := resolvePath(opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return nil, err
	}
	profileName, _ := firstSourced([2]string{opts.Profile, ""}, [2]string{os.Getenv("FENFA_PROFILE"), ""}, [2]string{cfg.ActiveProfile, ""}, [2]string{"default", ""})
	prof := cfg.Profiles[profileName]
	srv, srvSrc := firstSourced([2]string{opts.Server, "flag"}, [2]string{os.Getenv("FENFA_SERVER"), "env:FENFA_SERVER"}, [2]string{os.Getenv("FENFA_URL"), "env:FENFA_URL"}, [2]string{prof.Server, "profile:" + profileName})
	tok, tokSrc := firstSourced([2]string{opts.Token, "flag"}, [2]string{os.Getenv("FENFA_TOKEN"), "env:FENFA_TOKEN"}, [2]string{prof.Token, "profile:" + profileName})
	up, _ := firstSourced([2]string{opts.UploadServer, ""}, [2]string{os.Getenv("FENFA_UPLOAD_URL"), ""}, [2]string{prof.UploadServer, ""})
	return &ResolvedConfig{
		ConfigPath: cfgPath, Profile: profileName, Server: NormalizeServerURL(srv), ServerSource: srvSrc,
		Token: tok, TokenSet: tok != "", TokenSource: tokSrc, UploadServer: NormalizeServerURL(up),
	}, nil
}

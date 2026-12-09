package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Profile stores connection settings for one Fenfa instance.
type Profile struct {
	Server       string `json:"server"`
	Token        string `json:"token,omitempty"`
	UploadServer string `json:"upload_server,omitempty"`
}

// ConfigFile is the persisted CLI configuration at ~/.config/fenfa/config.json.
type ConfigFile struct {
	ActiveProfile string             `json:"active_profile,omitempty"`
	Profiles      map[string]Profile `json:"profiles"`
}

// ResolveOptions contains explicit CLI overrides for auth/server resolution.
type ResolveOptions struct {
	ConfigPath   string
	Profile      string
	Server       string
	Token        string
	UploadServer string
}

// ResolvedConfig represents the effective connection settings and their sources.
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

// DefaultConfigPath returns ~/.config/fenfa/config.json (respecting XDG_CONFIG_HOME / FENFA_CONFIG).
func DefaultConfigPath() (string, error) {
	if envPath := strings.TrimSpace(os.Getenv("FENFA_CONFIG")); envPath != "" {
		return envPath, nil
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

// LoadConfig reads the CLI config file. Missing file returns an empty config without error.
func LoadConfig(path string) (*ConfigFile, error) {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &ConfigFile{
				ActiveProfile: "default",
				Profiles:      map[string]Profile{},
			}, nil
		}
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg ConfigFile
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	if cfg.ActiveProfile == "" {
		cfg.ActiveProfile = "default"
	}
	return &cfg, nil
}

// SaveConfig atomically writes the CLI config file with 0600 permissions.
func SaveConfig(path string, cfg *ConfigFile) error {
	if path == "" {
		var err error
		path, err = DefaultConfigPath()
		if err != nil {
			return err
		}
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	if cfg.ActiveProfile == "" {
		cfg.ActiveProfile = "default"
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("chmod config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// NormalizeServerURL trims whitespace and trailing slashes, defaulting bare hosts to https://.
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

// Resolve merges flags > environment variables > saved profile config.
func Resolve(opts ResolveOptions) (*ResolvedConfig, error) {
	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		var err error
		cfgPath, err = DefaultConfigPath()
		if err != nil {
			return nil, err
		}
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return nil, err
	}

	profileName := strings.TrimSpace(opts.Profile)
	if profileName == "" {
		profileName = strings.TrimSpace(os.Getenv("FENFA_PROFILE"))
	}
	if profileName == "" {
		profileName = cfg.ActiveProfile
	}
	if profileName == "" {
		profileName = "default"
	}

	prof := cfg.Profiles[profileName]
	res := &ResolvedConfig{
		ConfigPath: cfgPath,
		Profile:    profileName,
	}

	// Server precedence: flag > FENFA_SERVER > FENFA_URL > profile
	switch {
	case strings.TrimSpace(opts.Server) != "":
		res.Server = NormalizeServerURL(opts.Server)
		res.ServerSource = "flag"
	case strings.TrimSpace(os.Getenv("FENFA_SERVER")) != "":
		res.Server = NormalizeServerURL(os.Getenv("FENFA_SERVER"))
		res.ServerSource = "env:FENFA_SERVER"
	case strings.TrimSpace(os.Getenv("FENFA_URL")) != "":
		res.Server = NormalizeServerURL(os.Getenv("FENFA_URL"))
		res.ServerSource = "env:FENFA_URL"
	case strings.TrimSpace(prof.Server) != "":
		res.Server = NormalizeServerURL(prof.Server)
		res.ServerSource = "profile:" + profileName
	default:
		res.ServerSource = "unset"
	}

	// Token precedence: flag > FENFA_TOKEN > profile
	switch {
	case strings.TrimSpace(opts.Token) != "":
		res.Token = strings.TrimSpace(opts.Token)
		res.TokenSource = "flag"
	case strings.TrimSpace(os.Getenv("FENFA_TOKEN")) != "":
		res.Token = strings.TrimSpace(os.Getenv("FENFA_TOKEN"))
		res.TokenSource = "env:FENFA_TOKEN"
	case strings.TrimSpace(prof.Token) != "":
		res.Token = strings.TrimSpace(prof.Token)
		res.TokenSource = "profile:" + profileName
	default:
		res.TokenSource = "unset"
	}
	res.TokenSet = res.Token != ""

	// Upload server override precedence: flag > FENFA_UPLOAD_URL > profile
	switch {
	case strings.TrimSpace(opts.UploadServer) != "":
		res.UploadServer = NormalizeServerURL(opts.UploadServer)
	case strings.TrimSpace(os.Getenv("FENFA_UPLOAD_URL")) != "":
		res.UploadServer = NormalizeServerURL(os.Getenv("FENFA_UPLOAD_URL"))
	case strings.TrimSpace(prof.UploadServer) != "":
		res.UploadServer = NormalizeServerURL(prof.UploadServer)
	}

	return res, nil
}

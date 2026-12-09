package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Server struct {
		Port             string   `json:"port"`
		BaseURL          string   `json:"base_url"`          // Deprecated: use PrimaryDomain instead
		PrimaryDomain    string   `json:"primary_domain"`    // Primary domain for Apple communication (UDID callback, manifest)
		SecondaryDomains []string `json:"secondary_domains"` // Secondary domains for distribution
		Organization     string   `json:"organization"`      // Organization name for mobileconfig
		BundleIDPrefix   string   `json:"bundle_id_prefix"`  // Bundle ID prefix (e.g., com.yourcompany.fenfa)
		DataDir          string   `json:"data_dir"`
		DBPath           string   `json:"db_path"`
		DevProxyFront    string   `json:"dev_proxy_front"`
		DevProxyAdmin    string   `json:"dev_proxy_admin"`
		MCPEnabled       bool     `json:"mcp_enabled"`
		SigningDir       string   `json:"signing_dir"`
	} `json:"server"`
	Auth struct {
		UploadTokens []string `json:"upload_tokens"`
		AdminTokens  []string `json:"admin_tokens"`
	} `json:"auth"`
}

func Default() *Config {
	c := &Config{}
	c.Server.Port = "8000"
	c.Server.PrimaryDomain = "http://localhost:8000"
	c.Server.SecondaryDomains = []string{}
	c.Server.Organization = "Fenfa Distribution"
	c.Server.BundleIDPrefix = "com.fenfa.profile"
	c.Server.DataDir = "data"
	return c
}

// Load reads a named file, or uses config.json when present if path is empty.
func Load(path string) (*Config, error) {
	required := path != ""
	if !required {
		path = "config.json"
	}
	c := Default()
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if c == nil {
			return nil, fmt.Errorf("parse %s: expected a configuration object", path)
		}
	case required || !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("read server configuration: %w", err)
	}
	if c.Server.PrimaryDomain == "" && c.Server.BaseURL != "" {
		c.Server.PrimaryDomain = c.Server.BaseURL
	}
	if err := applyEnv(c); err != nil {
		return nil, err
	}
	if c.Server.MCPEnabled {
		u, err := url.Parse(c.GetPrimaryDomain())
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || (u.Path != "" && u.EscapedPath() != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return nil, errors.New("MCP requires server.primary_domain to be an HTTP or HTTPS origin, such as https://fenfa.example.com")
		}
	}
	if len(c.Auth.AdminTokens) == 0 {
		return nil, errors.New("configure FENFA_ADMIN_TOKEN or auth.admin_tokens before starting the server")
	}
	for _, group := range [][]string{c.Auth.AdminTokens, c.Auth.UploadTokens} {
		for _, token := range group {
			switch strings.TrimSpace(token) {
			case "", "dev-admin-token", "dev-upload-token", "change-me":
				return nil, errors.New("server credentials contain an empty or example token; provide your own token")
			}
		}
	}
	return c, nil
}

// applyEnv overrides config values with environment variables if set.
func applyEnv(c *Config) error {
	if v := os.Getenv("FENFA_PORT"); v != "" {
		c.Server.Port = v
	}
	if v := os.Getenv("FENFA_DATA_DIR"); v != "" {
		c.Server.DataDir = v
		c.Server.DBPath = ""
	}
	if v := os.Getenv("FENFA_DB_PATH"); v != "" {
		c.Server.DBPath = v
	}
	if v := os.Getenv("FENFA_SIGNING_DIR"); v != "" {
		c.Server.SigningDir = v
	}
	if v := os.Getenv("FENFA_PRIMARY_DOMAIN"); v != "" {
		c.Server.PrimaryDomain = v
	}
	if v := os.Getenv("FENFA_ADMIN_TOKEN"); v != "" {
		c.Auth.AdminTokens = []string{v}
	}
	if v := os.Getenv("FENFA_UPLOAD_TOKEN"); v != "" {
		c.Auth.UploadTokens = []string{v}
	}
	if v := os.Getenv("FENFA_MCP_ENABLED"); v != "" {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("FENFA_MCP_ENABLED must be true or false")
		}
		c.Server.MCPEnabled = enabled
	}
	return nil
}

// GetPrimaryDomain returns the primary domain for Apple communication
func (c *Config) GetPrimaryDomain() string {
	if c.Server.PrimaryDomain != "" {
		return c.Server.PrimaryDomain
	}
	if c.Server.BaseURL != "" {
		return c.Server.BaseURL
	}
	return "http://localhost:8000"
}

// GetOrganization returns the organization name for mobileconfig
func (c *Config) GetOrganization() string {
	if c.Server.Organization != "" {
		return c.Server.Organization
	}
	return "Fenfa Distribution"
}

// GetBundleIDPrefix returns the bundle ID prefix for mobileconfig
func (c *Config) GetBundleIDPrefix() string {
	if c.Server.BundleIDPrefix != "" {
		return c.Server.BundleIDPrefix
	}
	return "com.fenfa.profile"
}

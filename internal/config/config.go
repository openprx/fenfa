package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Server struct {
		Port             string   `json:"port"`
		BaseURL          string   `json:"base_url"`
		PrimaryDomain    string   `json:"primary_domain"`
		SecondaryDomains []string `json:"secondary_domains"`
		Organization     string   `json:"organization"`
		BundleIDPrefix   string   `json:"bundle_id_prefix"`
		DataDir          string   `json:"data_dir"`
		DBPath           string   `json:"db_path"`
		DevProxyFront    string   `json:"dev_proxy_front"`
		DevProxyAdmin    string   `json:"dev_proxy_admin"`
		MCPEnabled       bool     `json:"mcp_enabled"`
		SigningDir       string   `json:"signing_dir"`
		PrivateS3        bool     `json:"private_s3"`
		LANCache         LANCache `json:"lan_cache"`
		// SecretKey encrypts signing material in the database. It is read
		// only from FENFA_SECRET_KEY so it never lands in config files or /data.
		SecretKey []byte `json:"-"`
	} `json:"server"`
	Auth struct {
		AdminTokens []string `json:"admin_tokens"`
	} `json:"auth"`
}

type LANCache struct {
	Origin         string   `json:"origin"`
	OfficeNetworks []string `json:"office_networks"`
	TrustedProxies []string `json:"trusted_proxies"`
	Key            []byte   `json:"-"`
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

func Load(path string) (*Config, error) {
	required := path != ""
	if !required {
		path = "config.json"
	}
	c := Default()
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if c == nil {
			return nil, fmt.Errorf("parse %s: expected a configuration object", path)
		}
	} else if required || !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read server configuration: %w", err)
	}
	if c.Server.PrimaryDomain == "" && c.Server.BaseURL != "" {
		c.Server.PrimaryDomain = c.Server.BaseURL
	}
	if err := applyEnv(c); err != nil {
		return nil, err
	}
	if err := c.validateLANCache(); err != nil {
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
	for _, token := range c.Auth.AdminTokens {
		switch strings.TrimSpace(token) {
		case "", "dev-admin-token", "dev-upload-token", "change-me":
			return nil, errors.New("server credentials contain an empty or example token; provide your own token")
		}
	}
	return c, nil
}

func applyEnv(c *Config) error {
	for env, dst := range map[string]*string{
		"FENFA_PORT": &c.Server.Port, "FENFA_DB_PATH": &c.Server.DBPath,
		"FENFA_SIGNING_DIR": &c.Server.SigningDir, "FENFA_PRIMARY_DOMAIN": &c.Server.PrimaryDomain,
	} {
		if v := os.Getenv(env); v != "" {
			*dst = v
		}
	}
	if v := os.Getenv("FENFA_DATA_DIR"); v != "" {
		c.Server.DataDir = v
		if os.Getenv("FENFA_DB_PATH") == "" {
			c.Server.DBPath = ""
		}
	}
	if v := os.Getenv("FENFA_ADMIN_TOKEN"); v != "" {
		c.Auth.AdminTokens = []string{v}
	}
	if v := os.Getenv("FENFA_MCP_ENABLED"); v != "" {
		enabled, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("FENFA_MCP_ENABLED must be true or false")
		}
		c.Server.MCPEnabled = enabled
	}
	if v := os.Getenv("FENFA_SECRET_KEY"); v != "" {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v))
		if err != nil || len(key) != 32 {
			return errors.New("FENFA_SECRET_KEY must be 32 random bytes in base64 (openssl rand -base64 32)")
		}
		c.Server.SecretKey = key
	}
	return nil
}

func (c *Config) validateLANCache() error {
	cache := &c.Server.LANCache
	if cache.Origin == "" {
		return nil
	}
	cache.Origin = strings.TrimRight(cache.Origin, "/")
	if !c.Server.PrivateS3 || !IsHTTPSOrigin(cache.Origin) || len(cache.OfficeNetworks) == 0 {
		return errors.New("lan_cache requires private_s3, an HTTPS origin and office_networks")
	}
	for _, network := range cache.OfficeNetworks {
		if _, err := netip.ParsePrefix(network); err != nil {
			return fmt.Errorf("invalid office network %q: use CIDR notation", network)
		}
	}
	var err error
	cache.Key, err = LANCacheKey()
	return err
}

func IsHTTPSOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.EscapedPath() == "" && u.RawQuery == "" && !u.ForceQuery && !strings.Contains(raw, "#")
}

func LANCacheKey() ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("FENFA_LAN_CACHE_KEY"))
	if err != nil || len(key) != 32 {
		return nil, errors.New("FENFA_LAN_CACHE_KEY must be 32 random bytes in base64 (openssl rand -base64 32)")
	}
	return key, nil
}

func (c *Config) GetPrimaryDomain() string {
	if c.Server.PrimaryDomain != "" {
		return c.Server.PrimaryDomain
	}
	if c.Server.BaseURL != "" {
		return c.Server.BaseURL
	}
	return "http://localhost:8000"
}

func (c *Config) GetSecondaryDomains() []string { return c.Server.SecondaryDomains }

func (c *Config) GetOrganization() string {
	if c.Server.Organization != "" {
		return c.Server.Organization
	}
	return "Fenfa Distribution"
}

func (c *Config) GetBundleIDPrefix() string {
	if c.Server.BundleIDPrefix != "" {
		return c.Server.BundleIDPrefix
	}
	return "com.fenfa.profile"
}

package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runAuth(ctx context.Context, args []string) error {
	if len(args) == 0 || (a.Global.Help && len(args) == 0) {
		a.printAuthHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	if a.Global.Help && len(rest) == 0 && sub != "login" && sub != "status" && sub != "profiles" && sub != "use" && sub != "logout" {
		a.printAuthHelp()
		return nil
	}
	switch sub {
	case "login":
		return a.runAuthLogin(ctx, rest)
	case "status", "whoami":
		return a.runAuthStatus(ctx, rest)
	case "profiles", "list":
		return a.runAuthProfiles()
	case "use":
		return a.runAuthUse(rest)
	case "logout":
		return a.runAuthLogout(rest)
	default:
		if a.Global.Help {
			a.printAuthHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown auth subcommand %q", sub)}
	}
}

func (a *App) printAuthHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa auth <subcommand> [flags]

Manage Fenfa server connections and authentication profiles.

Subcommands:
  login      Save server URL and token to a profile (verifies connectivity by default)
  status     Show active profile, config sources, server health, and token scope
  profiles   List all saved profiles
  use        Switch the default active profile
  logout     Remove saved credentials for a profile
`)
}

func (a *App) runAuthLogin(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa auth login --server <url> (--token <token> | --token-stdin) [flags]

Flags:
  --server <url>          Fenfa server base URL (e.g. https://ota.example.com)
  --token <token>         Admin or upload auth token
  --token-stdin           Read auth token from stdin (avoids shell history exposure)
  --upload-server <url>   Optional separate upload domain URL
  --profile <name>        Profile name to save (default: active or "default")
  --no-verify             Skip live /healthz and /api/whoami check before saving
  --no-activate           Do not set this profile as active
`)
		return nil
	}

	fs := flag.NewFlagSet("auth login", flag.ContinueOnError)
	tokenStdin := fs.Bool("token-stdin", false, "read token from stdin")
	noVerify := fs.Bool("no-verify", false, "skip server verification")
	noActivate := fs.Bool("no-activate", false, "do not set profile as active")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	serverURL := client.NormalizeServerURL(a.Global.Server)
	token := strings.TrimSpace(a.Global.Token)
	if *tokenStdin {
		raw, err := io.ReadAll(a.Stdin)
		if err != nil {
			return fmt.Errorf("read token from stdin: %w", err)
		}
		token = strings.TrimSpace(string(raw))
	}
	if serverURL == "" {
		return &UsageError{Code: "MISSING_SERVER", Message: "--server <url> is required"}
	}
	if token == "" {
		return &UsageError{Code: "MISSING_TOKEN", Message: "--token <token> or --token-stdin is required"}
	}

	cfgPath := a.Global.ConfigPath
	if cfgPath == "" {
		var err error
		cfgPath, err = client.DefaultConfigPath()
		if err != nil {
			return err
		}
	}
	cfg, err := client.LoadConfig(cfgPath)
	if err != nil {
		return err
	}

	profileName := strings.TrimSpace(a.Global.Profile)
	if profileName == "" {
		profileName = cfg.ActiveProfile
	}
	if profileName == "" {
		profileName = "default"
	}

	var verifiedScope string
	var verifiedScopes []string
	if !*noVerify {
		c := client.New(serverURL, token)
		c.UserAgent = "fenfa-cli/" + a.Version
		if _, err := c.Health(ctx); err != nil {
			return err
		}
		who, err := c.WhoAmI(ctx)
		if err != nil {
			// Fallback for older Fenfa servers without /api/whoami: probe /admin/api/products?limit=1
			var apiErr *client.APIError
			if isAPIStatus(err, 404, &apiErr) {
				if _, pErr := c.ListProducts(ctx, client.ListProductsOptions{Limit: 1}); pErr != nil {
					return pErr
				}
				verifiedScope = "admin"
				verifiedScopes = []string{"upload", "admin"}
			} else {
				return err
			}
		} else {
			verifiedScope = who.Scope
			verifiedScopes = who.Scopes
		}
	}

	cfg.Profiles[profileName] = client.Profile{
		Server:       serverURL,
		Token:        token,
		UploadServer: client.NormalizeServerURL(a.Global.UploadServer),
	}
	if !*noActivate {
		cfg.ActiveProfile = profileName
	}
	if err := client.SaveConfig(cfgPath, cfg); err != nil {
		return err
	}

	result := map[string]any{
		"profile":     profileName,
		"active":      cfg.ActiveProfile == profileName,
		"server":      serverURL,
		"config_path": cfgPath,
		"verified":    !*noVerify,
	}
	if verifiedScope != "" {
		result["scope"] = verifiedScope
		result["scopes"] = verifiedScopes
	}
	if a.Global.UploadServer != "" {
		result["upload_server"] = client.NormalizeServerURL(a.Global.UploadServer)
	}

	if a.Global.JSON {
		a.writeJSON(result)
		return nil
	}
	fmt.Fprintf(a.Stdout, "Saved profile %q (%s)", profileName, serverURL)
	if verifiedScope != "" {
		fmt.Fprintf(a.Stdout, " — verified scope: %s", verifiedScope)
	}
	fmt.Fprintf(a.Stdout, "\nConfig: %s\n", cfgPath)
	return nil
}

func (a *App) runAuthStatus(ctx context.Context, _ []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa auth status [--profile <name>] [--json]\n\nShow active configuration, server health, and token permission scope.\n")
		return nil
	}
	res, err := a.resolveConfig()
	if err != nil {
		return err
	}

	out := map[string]any{
		"config_path":   res.ConfigPath,
		"profile":       res.Profile,
		"server":        res.Server,
		"server_source": res.ServerSource,
		"token_set":     res.TokenSet,
		"token_source":  res.TokenSource,
		"upload_server": res.UploadServer,
		"healthy":       false,
		"authenticated": false,
	}

	if res.Server != "" {
		c := client.New(res.Server, res.Token)
		c.UserAgent = "fenfa-cli/" + a.Version
		if _, err := c.Health(ctx); err == nil {
			out["healthy"] = true
		} else {
			out["health_error"] = err.Error()
		}
		if res.TokenSet {
			who, err := c.WhoAmI(ctx)
			if err == nil {
				out["authenticated"] = true
				out["scope"] = who.Scope
				out["scopes"] = who.Scopes
			} else {
				var apiErr *client.APIError
				if isAPIStatus(err, 404, &apiErr) {
					if _, pErr := c.ListProducts(ctx, client.ListProductsOptions{Limit: 1}); pErr == nil {
						out["authenticated"] = true
						out["scope"] = "admin"
						out["scopes"] = []string{"upload", "admin"}
					} else {
						out["auth_error"] = pErr.Error()
					}
				} else {
					out["auth_error"] = err.Error()
				}
			}
		}
	}

	if a.Global.JSON {
		a.writeJSON(out)
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintf(tw, "Profile:\t%s\n", res.Profile)
	fmt.Fprintf(tw, "Config:\t%s\n", res.ConfigPath)
	fmt.Fprintf(tw, "Server:\t%s (%s)\n", valueOrDash(res.Server), res.ServerSource)
	fmt.Fprintf(tw, "Token:\t%v (%s)\n", res.TokenSet, res.TokenSource)
	if res.UploadServer != "" {
		fmt.Fprintf(tw, "Upload Server:\t%s\n", res.UploadServer)
	}
	fmt.Fprintf(tw, "Healthy:\t%v\n", out["healthy"])
	fmt.Fprintf(tw, "Authenticated:\t%v\n", out["authenticated"])
	if s, ok := out["scope"].(string); ok && s != "" {
		fmt.Fprintf(tw, "Scope:\t%s\n", s)
	}
	if e, ok := out["health_error"].(string); ok {
		fmt.Fprintf(tw, "Health Error:\t%s\n", e)
	}
	if e, ok := out["auth_error"].(string); ok {
		fmt.Fprintf(tw, "Auth Error:\t%s\n", e)
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runAuthProfiles() error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa auth profiles [--json]\n")
		return nil
	}
	cfg, err := client.LoadConfig(a.Global.ConfigPath)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(cfg.Profiles))
	for name := range cfg.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)

	items := make([]map[string]any, 0, len(names))
	for _, name := range names {
		p := cfg.Profiles[name]
		items = append(items, map[string]any{
			"name":          name,
			"active":        name == cfg.ActiveProfile,
			"server":        p.Server,
			"token_set":     p.Token != "",
			"upload_server": p.UploadServer,
		})
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"active_profile": cfg.ActiveProfile,
			"profiles":       items,
		})
		return nil
	}
	if len(items) == 0 {
		fmt.Fprintln(a.Stdout, "No profiles configured. Run `fenfa auth login --server <url> --token <token>`.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "ACTIVE\tPROFILE\tSERVER\tTOKEN")
	for _, item := range items {
		mark := ""
		if item["active"].(bool) {
			mark = "*"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%v\n", mark, item["name"], item["server"], item["token_set"])
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runAuthUse(args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa auth use <profile>\n")
		return nil
	}
	if len(args) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa auth use <profile>"}
	}
	name := args[0]
	cfgPath := a.Global.ConfigPath
	cfg, err := client.LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	if _, ok := cfg.Profiles[name]; !ok {
		return &client.APIError{StatusCode: 404, Code: "PROFILE_NOT_FOUND", Message: fmt.Sprintf("profile %q not found", name)}
	}
	cfg.ActiveProfile = name
	if err := client.SaveConfig(cfgPath, cfg); err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"active_profile": name, "server": cfg.Profiles[name].Server})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Switched active profile to %q (%s)\n", name, cfg.Profiles[name].Server)
	return nil
}

func (a *App) runAuthLogout(args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa auth logout [--profile <name>]\n")
		return nil
	}
	cfgPath := a.Global.ConfigPath
	cfg, err := client.LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(a.Global.Profile)
	if name == "" && len(args) > 0 {
		name = args[0]
	}
	if name == "" {
		name = cfg.ActiveProfile
	}
	if name == "" {
		name = "default"
	}
	delete(cfg.Profiles, name)
	if cfg.ActiveProfile == name {
		cfg.ActiveProfile = "default"
	}
	if err := client.SaveConfig(cfgPath, cfg); err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"removed_profile": name})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Removed profile %q\n", name)
	return nil
}

func (a *App) runDoctor(ctx context.Context, _ []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa doctor [--json]\n\nRun diagnostics against the configured Fenfa server.\n")
		return nil
	}
	res, err := a.resolveConfig()
	if err != nil {
		return err
	}

	checks := make([]map[string]any, 0, 5)
	allOK := true

	// 1. Config check
	if res.Server == "" {
		allOK = false
		checks = append(checks, map[string]any{
			"name":    "config.server",
			"ok":      false,
			"message": "server URL not configured",
		})
	} else {
		checks = append(checks, map[string]any{
			"name":    "config.server",
			"ok":      true,
			"message": fmt.Sprintf("%s (%s)", res.Server, res.ServerSource),
		})
	}

	if !res.TokenSet {
		allOK = false
		checks = append(checks, map[string]any{
			"name":    "config.token",
			"ok":      false,
			"message": "auth token not configured",
		})
	} else {
		checks = append(checks, map[string]any{
			"name":    "config.token",
			"ok":      true,
			"message": fmt.Sprintf("configured (%s)", res.TokenSource),
		})
	}

	if res.Server != "" {
		c := client.New(res.Server, res.Token)
		c.UserAgent = "fenfa-cli/" + a.Version

		// 2. Healthz
		if _, err := c.Health(ctx); err != nil {
			allOK = false
			checks = append(checks, map[string]any{"name": "server.healthz", "ok": false, "message": err.Error()})
		} else {
			checks = append(checks, map[string]any{"name": "server.healthz", "ok": true, "message": "ok"})
		}

		// 3. Auth scope
		if res.TokenSet {
			var scope string
			who, err := c.WhoAmI(ctx)
			if err == nil {
				scope = who.Scope
				checks = append(checks, map[string]any{"name": "auth.whoami", "ok": true, "message": "scope=" + who.Scope})
			} else {
				var apiErr *client.APIError
				if isAPIStatus(err, 404, &apiErr) {
					if _, pErr := c.ListProducts(ctx, client.ListProductsOptions{Limit: 1}); pErr == nil {
						scope = "admin"
						checks = append(checks, map[string]any{"name": "auth.whoami", "ok": true, "message": "scope=admin (legacy probe)"})
					} else {
						allOK = false
						checks = append(checks, map[string]any{"name": "auth.whoami", "ok": false, "message": pErr.Error()})
					}
				} else {
					allOK = false
					checks = append(checks, map[string]any{"name": "auth.whoami", "ok": false, "message": err.Error()})
				}
			}

			// 4. Upload / storage config + Apple status (admin only)
			if scope == "admin" {
				if uc, err := c.UploadConfig(ctx); err == nil {
					msg := "storage=" + uc.StorageType
					if uc.UploadDomain != "" {
						msg += ", upload_domain=" + uc.UploadDomain
					}
					checks = append(checks, map[string]any{"name": "server.storage", "ok": true, "message": msg})
				}
				if st, err := c.AppleStatus(ctx); err == nil {
					checks = append(checks, map[string]any{
						"name":    "apple.api",
						"ok":      !st.Configured || st.Connected,
						"message": st.Message,
					})
				}
			}
		}
	}

	result := map[string]any{
		"ok":      allOK,
		"profile": res.Profile,
		"server":  res.Server,
		"checks":  checks,
	}
	if a.Global.JSON {
		a.writeJSON(result)
	} else {
		tw := a.newTabWriter()
		fmt.Fprintln(tw, "STATUS\tCHECK\tDETAIL")
		for _, ch := range checks {
			status := "PASS"
			if !ch["ok"].(bool) {
				status = "FAIL"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", status, ch["name"], ch["message"])
		}
		_ = tw.Flush()
	}
	if !allOK {
		return &client.APIError{StatusCode: 500, Code: "DOCTOR_FAILED", Message: "one or more diagnostic checks failed"}
	}
	return nil
}

func isAPIStatus(err error, status int, out **client.APIError) bool {
	if err == nil {
		return false
	}
	if apiErr, ok := err.(*client.APIError); ok && apiErr.StatusCode == status {
		if out != nil {
			*out = apiErr
		}
		return true
	}
	return false
}

func valueOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

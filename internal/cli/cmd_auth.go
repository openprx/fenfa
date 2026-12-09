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
	return a.dispatch(args, "auth", "fenfa auth <login|status|profiles|use|logout> [flags]", map[string]func([]string) error{
		"login":    func(r []string) error { return a.runAuthLogin(ctx, r) },
		"status":   func([]string) error { return a.runAuthStatus(ctx) },
		"whoami":   func([]string) error { return a.runAuthStatus(ctx) },
		"profiles": func([]string) error { return a.runAuthProfiles() },
		"list":     func([]string) error { return a.runAuthProfiles() },
		"use":      a.runAuthUse,
		"logout":   a.runAuthLogout,
	})
}

func probeTokenScope(ctx context.Context, c *client.Client) (string, []string, error) {
	if who, err := c.WhoAmI(ctx); err == nil {
		return who.Scope, who.Scopes, nil
	} else if isAPIStatus(err, 404, nil) {
		if _, pErr := c.ListProducts(ctx, client.ListProductsOptions{Limit: 1}); pErr != nil {
			return "", nil, pErr
		}
		return "admin", []string{"upload", "admin"}, nil
	} else {
		return "", nil, err
	}
}

func (a *App) runAuthLogin(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa auth login --server <url> (--token <token> | --token-stdin) [--upload-server <url>] [--profile <name>] [--no-verify] [--no-activate]")
		return nil
	}
	fs := flag.NewFlagSet("auth login", flag.ContinueOnError)
	tokenStdin, noVerify, noActivate := fs.Bool("token-stdin", false, ""), fs.Bool("no-verify", false, ""), fs.Bool("no-activate", false, "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	serverURL, token := client.NormalizeServerURL(a.Global.Server), strings.TrimSpace(a.Global.Token)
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
		if cfgPath, err = client.DefaultConfigPath(); err != nil {
			return err
		}
	}
	cfg, err := client.LoadConfig(cfgPath)
	if err != nil {
		return err
	}
	profileName := firstNonEmpty(a.Global.Profile, cfg.ActiveProfile, "default")
	var scope string
	var scopes []string
	if !*noVerify {
		c := client.New(serverURL, token)
		c.UserAgent = "fenfa-cli/" + a.Version
		if _, err := c.Health(ctx); err != nil {
			return err
		}
		if scope, scopes, err = probeTokenScope(ctx, c); err != nil {
			return err
		}
	}
	cfg.Profiles[profileName] = client.Profile{Server: serverURL, Token: token, UploadServer: client.NormalizeServerURL(a.Global.UploadServer)}
	if !*noActivate {
		cfg.ActiveProfile = profileName
	}
	if err := client.SaveConfig(cfgPath, cfg); err != nil {
		return err
	}
	res := map[string]any{"profile": profileName, "active": cfg.ActiveProfile == profileName, "server": serverURL, "config_path": cfgPath, "verified": !*noVerify}
	if scope != "" {
		res["scope"], res["scopes"] = scope, scopes
	}
	if a.Global.UploadServer != "" {
		res["upload_server"] = client.NormalizeServerURL(a.Global.UploadServer)
	}
	return a.emit(res, "Saved profile %q (%s)\nConfig: %s\n", profileName, serverURL, cfgPath)
}

func (a *App) runAuthStatus(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa auth status [--profile <name>] [--json]")
		return nil
	}
	res, err := a.resolveConfig()
	if err != nil {
		return err
	}
	out := map[string]any{
		"config_path": res.ConfigPath, "profile": res.Profile, "server": res.Server, "server_source": res.ServerSource,
		"token_set": res.TokenSet, "token_source": res.TokenSource, "upload_server": res.UploadServer, "healthy": false, "authenticated": false,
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
			if scope, scopes, err := probeTokenScope(ctx, c); err == nil {
				out["authenticated"], out["scope"], out["scopes"] = true, scope, scopes
			} else {
				out["auth_error"] = err.Error()
			}
		}
	}
	if a.Global.JSON {
		a.writeJSON(out)
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintf(tw, "Profile:\t%s\nConfig:\t%s\nServer:\t%s (%s)\nToken:\t%v (%s)\nHealthy:\t%v\nAuthenticated:\t%v\n",
		res.Profile, res.ConfigPath, valueOrDash(res.Server), res.ServerSource, res.TokenSet, res.TokenSource, out["healthy"], out["authenticated"])
	if s, _ := out["scope"].(string); s != "" {
		fmt.Fprintf(tw, "Scope:\t%s\n", s)
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runAuthProfiles() error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa auth profiles [--json]")
		return nil
	}
	cfg, err := client.LoadConfig(a.Global.ConfigPath)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(cfg.Profiles))
	for k := range cfg.Profiles {
		names = append(names, k)
	}
	sort.Strings(names)
	items, rows := make([]map[string]any, 0, len(names)), make([][]any, 0, len(names))
	for _, n := range names {
		p, active := cfg.Profiles[n], n == cfg.ActiveProfile
		items = append(items, map[string]any{"name": n, "active": active, "server": p.Server, "token_set": p.Token != "", "upload_server": p.UploadServer})
		mark := ""
		if active {
			mark = "*"
		}
		rows = append(rows, []any{mark, n, p.Server, p.Token != ""})
	}
	return a.emitTable(map[string]any{"active_profile": cfg.ActiveProfile, "profiles": items},
		"No profiles configured. Run `fenfa auth login --server <url> --token <token>`.", "ACTIVE\tPROFILE\tSERVER\tTOKEN", rows, "%s\t%s\t%s\t%v")
}

func (a *App) runAuthUse(args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa auth use <profile>")
		return nil
	}
	if len(args) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa auth use <profile>"}
	}
	cfg, err := client.LoadConfig(a.Global.ConfigPath)
	if err != nil {
		return err
	}
	p, ok := cfg.Profiles[args[0]]
	if !ok {
		return &client.APIError{StatusCode: 404, Code: "PROFILE_NOT_FOUND", Message: fmt.Sprintf("profile %q not found", args[0])}
	}
	cfg.ActiveProfile = args[0]
	if err := client.SaveConfig(a.Global.ConfigPath, cfg); err != nil {
		return err
	}
	return a.emit(map[string]any{"active_profile": args[0], "server": p.Server}, "Switched active profile to %q (%s)\n", args[0], p.Server)
}

func (a *App) runAuthLogout(args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa auth logout [--profile <name>]")
		return nil
	}
	cfg, err := client.LoadConfig(a.Global.ConfigPath)
	if err != nil {
		return err
	}
	argName := ""
	if len(args) > 0 {
		argName = args[0]
	}
	name := firstNonEmpty(a.Global.Profile, argName, cfg.ActiveProfile, "default")
	delete(cfg.Profiles, name)
	if cfg.ActiveProfile == name {
		cfg.ActiveProfile = "default"
	}
	if err := client.SaveConfig(a.Global.ConfigPath, cfg); err != nil {
		return err
	}
	return a.emit(map[string]any{"removed_profile": name}, "Removed profile %q\n", name)
}

func (a *App) runDoctor(ctx context.Context, _ []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa doctor [--json]")
		return nil
	}
	res, err := a.resolveConfig()
	if err != nil {
		return err
	}
	var checks []map[string]any
	var rows [][]any
	allOK := true
	add := func(name string, ok bool, msg string) {
		if !ok {
			allOK = false
		}
		checks = append(checks, map[string]any{"name": name, "ok": ok, "message": msg})
		st := "PASS"
		if !ok {
			st = "FAIL"
		}
		rows = append(rows, []any{st, name, msg})
	}
	srvMsg, tokMsg := "server URL not configured", "auth token not configured"
	if res.Server != "" {
		srvMsg = fmt.Sprintf("%s (%s)", res.Server, res.ServerSource)
	}
	if res.TokenSet {
		tokMsg = fmt.Sprintf("configured (%s)", res.TokenSource)
	}
	add("config.server", res.Server != "", srvMsg)
	add("config.token", res.TokenSet, tokMsg)
	if res.Server != "" {
		c := client.New(res.Server, res.Token)
		c.UserAgent = "fenfa-cli/" + a.Version
		if _, err := c.Health(ctx); err != nil {
			add("server.healthz", false, err.Error())
		} else {
			add("server.healthz", true, "ok")
		}
		if res.TokenSet {
			if scope, _, err := probeTokenScope(ctx, c); err != nil {
				add("auth.whoami", false, err.Error())
			} else {
				add("auth.whoami", true, "scope="+scope)
				if scope == "admin" {
					if uc, err := c.UploadConfig(ctx); err == nil {
						msg := "storage=" + uc.StorageType
						if uc.UploadDomain != "" {
							msg += ", upload_domain=" + uc.UploadDomain
						}
						add("server.storage", true, msg)
					}
					if st, err := c.AppleStatus(ctx); err == nil {
						ok := !st.Configured || st.Connected
						checks = append(checks, map[string]any{"name": "apple.api", "ok": ok, "message": st.Message})
						lbl := "PASS"
						if !ok {
							lbl = "FAIL"
						}
						rows = append(rows, []any{lbl, "apple.api", st.Message})
					}
				}
			}
		}
	}
	_ = a.emitTable(map[string]any{"ok": allOK, "profile": res.Profile, "server": res.Server, "checks": checks}, "", "STATUS\tCHECK\tDETAIL", rows, "%s\t%s\t%s")
	if !allOK {
		return &client.APIError{StatusCode: 500, Code: "DOCTOR_FAILED", Message: "one or more diagnostic checks failed"}
	}
	return nil
}

func isAPIStatus(err error, status int, out **client.APIError) bool {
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

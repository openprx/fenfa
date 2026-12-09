package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runSettings(ctx context.Context, args []string) error {
	return a.dispatch(args, "settings", "fenfa settings <get|set> [flags]", map[string]func([]string) error{
		"get":    func([]string) error { return a.runSettingsGet(ctx) },
		"show":   func([]string) error { return a.runSettingsGet(ctx) },
		"set":    func(r []string) error { return a.runSettingsSet(ctx, r) },
		"update": func(r []string) error { return a.runSettingsSet(ctx, r) },
	})
}

func (a *App) runSettingsGet(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa settings get [--json]")
		return nil
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	s, err := c.GetSettings(ctx)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(s)
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintf(tw, "Primary Domain:\t%s\nSecondary Domains:\t%s\nOrganization:\t%s\nStorage Type:\t%s\nUpload Domain:\t%s\nS3 Configured:\t%v (endpoint=%s bucket=%s)\nApple Configured:\t%v (key_id=%s team_id=%s)\n",
		valueOrDash(s.PrimaryDomain), valueOrDash(strings.Join(s.SecondaryDomains, ", ")), valueOrDash(s.Organization),
		valueOrDash(s.StorageType), valueOrDash(s.UploadDomain), s.S3Configured, valueOrDash(s.S3Endpoint), valueOrDash(s.S3Bucket),
		s.AppleConfigured, valueOrDash(s.AppleKeyID), valueOrDash(s.AppleTeamID))
	_ = tw.Flush()
	return nil
}

func (a *App) runSettingsSet(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa settings set [--primary-domain <url>] [--secondary-domains <a,b>] [--organization <n>] [--storage-type local|s3] [--upload-domain <url>] [--s3-*] [--apple-*]")
		return nil
	}
	fs := flag.NewFlagSet("settings set", flag.ContinueOnError)
	var f [14]optionalStringFlag
	for i, n := range []string{
		"primary-domain", "secondary-domains", "organization", "storage-type", "upload-domain",
		"s3-endpoint", "s3-bucket", "s3-access-key", "s3-secret-key", "s3-public-url",
		"apple-key-id", "apple-issuer-id", "apple-team-id", "apple-private-key-file",
	} {
		fs.Var(&f[i], n, "")
	}
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	cur, err := c.GetSettings(ctx)
	if err != nil {
		cur = &client.SystemSettings{SecondaryDomains: []string{}}
	}
	req := client.SystemSettingsUpdate{PrimaryDomain: cur.PrimaryDomain, SecondaryDomains: cur.SecondaryDomains, Organization: cur.Organization}
	if f[0].set {
		req.PrimaryDomain = f[0].value
	}
	if f[1].set {
		req.SecondaryDomains = []string{}
		for _, p := range strings.Split(f[1].value, ",") {
			if t := strings.TrimSpace(p); t != "" {
				req.SecondaryDomains = append(req.SecondaryDomains, t)
			}
		}
	}
	if f[2].set {
		req.Organization = f[2].value
	}
	for i, p := range []**string{&req.StorageType, &req.UploadDomain, &req.S3Endpoint, &req.S3Bucket, &req.S3AccessKey, &req.S3SecretKey, &req.S3PublicURL} {
		if f[3+i].set {
			v := f[3+i].value
			*p = &v
		}
	}
	for i, p := range []*string{&req.AppleKeyID, &req.AppleIssuerID, &req.AppleTeamID} {
		if f[10+i].set {
			*p = f[10+i].value
		}
	}
	if f[13].set {
		b, err := os.ReadFile(f[13].value)
		if err != nil {
			return &UsageError{Code: "KEY_FILE_ERROR", Message: err.Error()}
		}
		req.ApplePrivateKey = string(b)
	}
	if strings.TrimSpace(req.PrimaryDomain) == "" || strings.TrimSpace(req.Organization) == "" {
		return &UsageError{Code: "MISSING_REQUIRED_SETTINGS", Message: "primary_domain and organization must be set"}
	}
	u, err := c.UpdateSettings(ctx, req)
	if err != nil {
		return err
	}
	return a.emit(u, "Updated settings: primary_domain=%s organization=%s storage=%s\n", u.PrimaryDomain, u.Organization, u.StorageType)
}

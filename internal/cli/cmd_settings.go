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
	if len(args) == 0 {
		a.printSettingsHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "get", "show":
		return a.runSettingsGet(ctx)
	case "set", "update":
		return a.runSettingsSet(ctx, rest)
	default:
		if a.Global.Help {
			a.printSettingsHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown settings subcommand %q", sub)}
	}
}

func (a *App) printSettingsHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa settings <subcommand> [flags]

Read and update Fenfa system settings (secrets are always redacted on read).

Subcommands:
  get    Show current domains, organization, storage, and Apple API status
  set    Update one or more settings (automatically merges with current settings)
`)
}

func (a *App) runSettingsGet(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa settings get [--json]\n")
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
	fmt.Fprintf(tw, "Primary Domain:\t%s\n", valueOrDash(s.PrimaryDomain))
	fmt.Fprintf(tw, "Secondary Domains:\t%s\n", valueOrDash(strings.Join(s.SecondaryDomains, ", ")))
	fmt.Fprintf(tw, "Organization:\t%s\n", valueOrDash(s.Organization))
	fmt.Fprintf(tw, "Storage Type:\t%s\n", valueOrDash(s.StorageType))
	fmt.Fprintf(tw, "Upload Domain:\t%s\n", valueOrDash(s.UploadDomain))
	fmt.Fprintf(tw, "S3 Configured:\t%v (endpoint=%s bucket=%s)\n", s.S3Configured, valueOrDash(s.S3Endpoint), valueOrDash(s.S3Bucket))
	if s.S3PublicURL != "" {
		fmt.Fprintf(tw, "S3 Public URL:\t%s\n", s.S3PublicURL)
	}
	fmt.Fprintf(tw, "Apple Configured:\t%v (key_id=%s team_id=%s)\n", s.AppleConfigured, valueOrDash(s.AppleKeyID), valueOrDash(s.AppleTeamID))
	_ = tw.Flush()
	return nil
}

func (a *App) runSettingsSet(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa settings set [flags]

Updates system settings by merging only the flags you provide onto the current settings.

Flags:
  --primary-domain <url>         Primary distribution domain
  --secondary-domains <a,b>      Comma-separated secondary domains (pass "" to clear)
  --organization <name>          Organization name shown in iOS profiles & pages
  --storage-type <local|s3>      Artifact storage backend
  --upload-domain <url>          Optional separate upload domain
  --s3-endpoint <url>            S3/R2 endpoint URL
  --s3-bucket <name>             S3/R2 bucket name
  --s3-access-key <key>          S3/R2 access key ID
  --s3-secret-key <secret>       S3/R2 secret access key
  --s3-public-url <url>          S3/R2 public CDN/download URL
  --apple-key-id <id>            App Store Connect API Key ID
  --apple-issuer-id <uuid>       App Store Connect Issuer ID
  --apple-team-id <id>           Apple Developer Team ID
  --apple-private-key-file <p>   Path to .p8 PEM private key file
`)
		return nil
	}

	fs := flag.NewFlagSet("settings set", flag.ContinueOnError)
	var primaryDomain, secondaryDomains, organization optionalStringFlag
	var storageType, uploadDomain optionalStringFlag
	var s3Endpoint, s3Bucket, s3AccessKey, s3SecretKey, s3PublicURL optionalStringFlag
	var appleKeyID, appleIssuerID, appleTeamID, appleKeyFile optionalStringFlag

	fs.Var(&primaryDomain, "primary-domain", "primary domain")
	fs.Var(&secondaryDomains, "secondary-domains", "comma-separated secondary domains")
	fs.Var(&organization, "organization", "organization name")
	fs.Var(&storageType, "storage-type", "storage type (local|s3)")
	fs.Var(&uploadDomain, "upload-domain", "upload domain")
	fs.Var(&s3Endpoint, "s3-endpoint", "s3 endpoint")
	fs.Var(&s3Bucket, "s3-bucket", "s3 bucket")
	fs.Var(&s3AccessKey, "s3-access-key", "s3 access key")
	fs.Var(&s3SecretKey, "s3-secret-key", "s3 secret key")
	fs.Var(&s3PublicURL, "s3-public-url", "s3 public URL")
	fs.Var(&appleKeyID, "apple-key-id", "apple key id")
	fs.Var(&appleIssuerID, "apple-issuer-id", "apple issuer id")
	fs.Var(&appleTeamID, "apple-team-id", "apple team id")
	fs.Var(&appleKeyFile, "apple-private-key-file", "path to .p8 file")

	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}

	current, err := c.GetSettings(ctx)
	if err != nil {
		current = &client.SystemSettings{SecondaryDomains: []string{}}
	}

	req := client.SystemSettingsUpdate{
		PrimaryDomain:    current.PrimaryDomain,
		SecondaryDomains: current.SecondaryDomains,
		Organization:     current.Organization,
	}
	if primaryDomain.set {
		req.PrimaryDomain = primaryDomain.value
	}
	if secondaryDomains.set {
		if strings.TrimSpace(secondaryDomains.value) == "" {
			req.SecondaryDomains = []string{}
		} else {
			parts := strings.Split(secondaryDomains.value, ",")
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				if t := strings.TrimSpace(p); t != "" {
					out = append(out, t)
				}
			}
			req.SecondaryDomains = out
		}
	}
	if organization.set {
		req.Organization = organization.value
	}
	if storageType.set {
		req.StorageType = &storageType.value
	}
	if uploadDomain.set {
		req.UploadDomain = &uploadDomain.value
	}
	if s3Endpoint.set {
		req.S3Endpoint = &s3Endpoint.value
	}
	if s3Bucket.set {
		req.S3Bucket = &s3Bucket.value
	}
	if s3AccessKey.set {
		req.S3AccessKey = &s3AccessKey.value
	}
	if s3SecretKey.set {
		req.S3SecretKey = &s3SecretKey.value
	}
	if s3PublicURL.set {
		req.S3PublicURL = &s3PublicURL.value
	}
	if appleKeyID.set {
		req.AppleKeyID = appleKeyID.value
	}
	if appleIssuerID.set {
		req.AppleIssuerID = appleIssuerID.value
	}
	if appleTeamID.set {
		req.AppleTeamID = appleTeamID.value
	}
	if appleKeyFile.set {
		pemBytes, err := os.ReadFile(appleKeyFile.value)
		if err != nil {
			return &UsageError{Code: "KEY_FILE_ERROR", Message: err.Error()}
		}
		req.ApplePrivateKey = string(pemBytes)
	}

	if strings.TrimSpace(req.PrimaryDomain) == "" || strings.TrimSpace(req.Organization) == "" {
		return &UsageError{Code: "MISSING_REQUIRED_SETTINGS", Message: "primary_domain and organization must be set (either already configured or passed via --primary-domain and --organization)"}
	}

	updated, err := c.UpdateSettings(ctx, req)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(updated)
		return nil
	}
	fmt.Fprintf(a.Stdout, "Updated settings: primary_domain=%s organization=%s storage=%s\n",
		updated.PrimaryDomain, updated.Organization, updated.StorageType)
	return nil
}

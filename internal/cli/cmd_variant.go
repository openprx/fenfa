package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runVariant(ctx context.Context, args []string) error {
	if len(args) == 0 {
		a.printVariantHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return a.runVariantList(ctx, rest)
	case "create":
		return a.runVariantCreate(ctx, rest, false)
	case "ensure":
		return a.runVariantCreate(ctx, rest, true)
	case "update":
		return a.runVariantUpdate(ctx, rest)
	case "stats":
		return a.runVariantStats(ctx, rest)
	case "delete", "rm":
		return a.runVariantDelete(ctx, rest)
	default:
		if a.Global.Help {
			a.printVariantHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown variant subcommand %q", sub)}
	}
}

func (a *App) printVariantHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa variant <subcommand> [flags]

Manage platform variants (iOS, Android, macOS, Windows, Linux).

Subcommands:
  list      List variants (all or for a specific product)
  create    Create a new platform variant under a product
  ensure    Idempotently find or create a variant matching platform/arch/installer-type
  update    Update a variant's metadata
  stats     Show releases and download counts for a variant
  delete    Delete a variant and its releases (--yes required)
`)
}

func (a *App) runVariantList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa variant list [product-id-or-slug]\n")
		return nil
	}
	fs := flag.NewFlagSet("variant list", flag.ContinueOnError)
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}

	var items []client.Variant
	if len(pos) == 1 {
		detail, err := c.GetProduct(ctx, pos[0])
		if err != nil {
			return err
		}
		for i := range detail.Variants {
			detail.Variants[i].ProductID = detail.Product.ID
			detail.Variants[i].ProductName = detail.Product.Name
		}
		items = detail.Variants
	} else if len(pos) == 0 {
		items, err = c.ListVariants(ctx)
		if err != nil {
			return err
		}
	} else {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa variant list [product-id-or-slug]"}
	}

	if a.Global.JSON {
		a.writeJSON(map[string]any{"items": items, "total": len(items)})
		return nil
	}
	if len(items) == 0 {
		fmt.Fprintln(a.Stdout, "No variants found.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "ID\tPRODUCT\tPLATFORM\tARCH\tTYPE\tDISPLAY NAME\tIDENTIFIER")
	for _, v := range items {
		prod := v.ProductName
		if prod == "" {
			prod = v.ProductID
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			v.ID, valueOrDash(prod), v.Platform, valueOrDash(v.Arch), valueOrDash(v.InstallerType), valueOrDash(v.DisplayName), valueOrDash(v.Identifier))
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runVariantCreate(ctx context.Context, args []string, idempotent bool) error {
	verb := "create"
	if idempotent {
		verb = "ensure"
	}
	if a.Global.Help {
		fmt.Fprintf(a.Stdout, `Usage: fenfa variant %s <product-id-or-slug> --platform <platform> [flags]

Flags:
  --platform <p>         ios | android | macos | windows | linux (required)
  --arch <arch>          arm64 | x86_64 | universal | x86
  --installer-type <t>   ipa | apk | dmg | pkg | exe | msi | appimage | deb | rpm | tar.gz | zip
  --identifier <id>      Bundle ID / package name (optional; auto-filled on iOS/Android smart upload)
  --name <name>          Display name
  --min-os <ver>         Minimum OS requirement (e.g. "17.0", "14.0")
  --sort-order <n>       Display sort order
  --published=<bool>     Published state (default: true)
`, verb)
		return nil
	}

	fs := flag.NewFlagSet("variant "+verb, flag.ContinueOnError)
	platform := fs.String("platform", "", "platform")
	arch := fs.String("arch", "", "architecture")
	installerType := fs.String("installer-type", "", "installer type")
	identifier := fs.String("identifier", "", "bundle or package identifier")
	displayName := fs.String("name", "", "display name")
	minOS := fs.String("min-os", "", "minimum OS version")
	var sortOrder optionalIntFlag
	fs.Var(&sortOrder, "sort-order", "sort order")
	var published optionalBoolFlag
	fs.Var(&published, "published", "published")

	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: fmt.Sprintf("usage: fenfa variant %s <product-id-or-slug> --platform <platform>", verb)}
	}
	normPlatform := NormalizePlatform(*platform)
	if normPlatform == "" {
		return &UsageError{Code: "INVALID_PLATFORM", Message: "--platform must be one of: ios, android, macos, windows, linux"}
	}
	normArch := NormalizeArch(*arch)
	normInstaller := strings.ToLower(strings.TrimSpace(*installerType))

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}

	if idempotent {
		detail, err := c.GetProduct(ctx, pos[0])
		if err != nil {
			return err
		}
		matched := MatchVariant(detail.Variants, ArtifactSpec{
			Platform:      normPlatform,
			Arch:          normArch,
			InstallerType: normInstaller,
		})
		if matched != nil {
			if a.Global.JSON {
				a.writeJSON(map[string]any{"created": false, "variant": matched})
				return nil
			}
			fmt.Fprintf(a.Stdout, "Variant already exists: %s (%s/%s)\n", matched.ID, matched.Platform, valueOrDash(matched.Arch))
			return nil
		}
	}

	in := client.VariantInput{
		Platform:      normPlatform,
		Arch:          normArch,
		InstallerType: normInstaller,
		Identifier:    strings.TrimSpace(*identifier),
		DisplayName:   strings.TrimSpace(*displayName),
		MinOS:         strings.TrimSpace(*minOS),
	}
	if sortOrder.set {
		in.SortOrder = &sortOrder.value
	}
	if published.set {
		in.Published = &published.value
	}

	variant, err := c.CreateVariant(ctx, pos[0], in)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"created": true, "variant": variant})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Created variant %s (%s/%s)\n", variant.ID, variant.Platform, valueOrDash(variant.Arch))
	return nil
}

func (a *App) runVariantUpdate(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa variant update <variant-id> [flags]

Flags:
  --platform <p>         ios | android | macos | windows | linux
  --arch <arch>          arm64 | x86_64 | universal | x86
  --installer-type <t>   Installer type
  --identifier <id>      Bundle/package identifier
  --name <name>          Display name
  --min-os <ver>         Minimum OS requirement
  --sort-order <n>       Display sort order
  --published=<bool>     Published state
`)
		return nil
	}
	fs := flag.NewFlagSet("variant update", flag.ContinueOnError)
	platform := fs.String("platform", "", "platform")
	arch := fs.String("arch", "", "arch")
	installerType := fs.String("installer-type", "", "installer type")
	identifier := fs.String("identifier", "", "identifier")
	displayName := fs.String("name", "", "display name")
	minOS := fs.String("min-os", "", "min os")
	var sortOrder optionalIntFlag
	fs.Var(&sortOrder, "sort-order", "sort order")
	var published optionalBoolFlag
	fs.Var(&published, "published", "published")

	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa variant update <variant-id> [flags]"}
	}

	in := client.VariantInput{
		Arch:          NormalizeArch(*arch),
		InstallerType: strings.ToLower(strings.TrimSpace(*installerType)),
		Identifier:    strings.TrimSpace(*identifier),
		DisplayName:   strings.TrimSpace(*displayName),
		MinOS:         strings.TrimSpace(*minOS),
	}
	if *platform != "" {
		norm := NormalizePlatform(*platform)
		if norm == "" {
			return &UsageError{Code: "INVALID_PLATFORM", Message: "unsupported platform " + *platform}
		}
		in.Platform = norm
	}
	if sortOrder.set {
		in.SortOrder = &sortOrder.value
	}
	if published.set {
		in.Published = &published.value
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	variant, err := c.UpdateVariant(ctx, pos[0], in)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"variant": variant})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Updated variant %s (%s/%s)\n", variant.ID, variant.Platform, valueOrDash(variant.Arch))
	return nil
}

func (a *App) runVariantStats(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa variant stats <variant-id>\n")
		return nil
	}
	fs := flag.NewFlagSet("variant stats", flag.ContinueOnError)
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa variant stats <variant-id>"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	stats, err := c.GetVariantStats(ctx, pos[0])
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(stats)
		return nil
	}
	fmt.Fprintf(a.Stdout, "%s / %s (%s %s)\n", stats.Product.Name, stats.Variant.DisplayName, stats.Variant.Platform, stats.Variant.Arch)
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "RELEASE ID\tVERSION\tBUILD\tCHANNEL\tDOWNLOADS\tCREATED")
	for _, r := range stats.Releases {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%d\t%s\n",
			r.ID, valueOrDash(r.Version), r.Build, valueOrDash(r.Channel), r.DownloadCount, r.CreatedAt.Format("2006-01-02 15:04"))
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runVariantDelete(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa variant delete <variant-id> --yes\n")
		return nil
	}
	fs := flag.NewFlagSet("variant delete", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "confirm deletion")
	force := fs.Bool("force", false, "alias for --yes")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa variant delete <variant-id> --yes"}
	}
	if !*yes && !*force {
		return &UsageError{Code: "CONFIRMATION_REQUIRED", Message: "destructive action requires --yes flag"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	if err := c.DeleteVariant(ctx, pos[0]); err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"deleted": pos[0]})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Deleted variant %s\n", pos[0])
	return nil
}

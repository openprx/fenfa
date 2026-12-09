package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runVariant(ctx context.Context, args []string) error {
	return a.dispatch(args, "variant", "fenfa variant <list|create|ensure|update|stats|delete> [flags]", map[string]func([]string) error{
		"list":   func(r []string) error { return a.runVariantList(ctx, r) },
		"ls":     func(r []string) error { return a.runVariantList(ctx, r) },
		"create": func(r []string) error { return a.runVariantCreate(ctx, r, false) },
		"ensure": func(r []string) error { return a.runVariantCreate(ctx, r, true) },
		"update": func(r []string) error { return a.runVariantUpdate(ctx, r) },
		"stats":  func(r []string) error { return a.runVariantStats(ctx, r) },
		"delete": func(r []string) error {
			return a.confirmDelete(r, "variant", "fenfa variant delete <variant-id> --yes", func(c *client.Client, id string) error { return c.DeleteVariant(ctx, id) })
		},
		"rm": func(r []string) error {
			return a.confirmDelete(r, "variant", "fenfa variant delete <variant-id> --yes", func(c *client.Client, id string) error { return c.DeleteVariant(ctx, id) })
		},
	})
}

func (a *App) runVariantList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa variant list [product-id-or-slug]")
		return nil
	}
	pos, err := parseFlagsInterspersed(flag.NewFlagSet("variant list", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa variant list [product-id-or-slug]"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	var items []client.Variant
	if len(pos) == 1 {
		d, err := c.GetProduct(ctx, pos[0])
		if err != nil {
			return err
		}
		for i := range d.Variants {
			d.Variants[i].ProductID, d.Variants[i].ProductName = d.Product.ID, d.Product.Name
		}
		items = d.Variants
	} else if items, err = c.ListVariants(ctx); err != nil {
		return err
	}
	rows := make([][]any, 0, len(items))
	for _, v := range items {
		rows = append(rows, []any{v.ID, valueOrDash(firstNonEmpty(v.ProductName, v.ProductID)), v.Platform, valueOrDash(v.Arch), valueOrDash(v.InstallerType), valueOrDash(v.DisplayName), valueOrDash(v.Identifier)})
	}
	return a.emitTable(map[string]any{"items": items, "total": len(items)}, "No variants found.", "ID\tPRODUCT\tPLATFORM\tARCH\tTYPE\tDISPLAY NAME\tIDENTIFIER", rows, "%s\t%s\t%s\t%s\t%s\t%s\t%s")
}

func parseVariantFlags(name string, args []string) ([]string, client.VariantInput, string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	plat, arch, inst := fs.String("platform", "", ""), fs.String("arch", "", ""), fs.String("installer-type", "", "")
	ident, disp, minOS := fs.String("identifier", "", ""), fs.String("name", "", ""), fs.String("min-os", "", "")
	var sortOrder optionalIntFlag
	var published optionalBoolFlag
	fs.Var(&sortOrder, "sort-order", "")
	fs.Var(&published, "published", "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return nil, client.VariantInput{}, "", err
	}
	in := client.VariantInput{
		Arch: NormalizeArch(*arch), InstallerType: strings.ToLower(strings.TrimSpace(*inst)),
		Identifier: strings.TrimSpace(*ident), DisplayName: strings.TrimSpace(*disp), MinOS: strings.TrimSpace(*minOS),
	}
	if sortOrder.set {
		in.SortOrder = &sortOrder.value
	}
	if published.set {
		in.Published = &published.value
	}
	return pos, in, *plat, nil
}

func (a *App) runVariantCreate(ctx context.Context, args []string, idempotent bool) error {
	verb := "create"
	if idempotent {
		verb = "ensure"
	}
	if a.Global.Help {
		fmt.Fprintf(a.Stdout, "Usage: fenfa variant %s <product-id-or-slug> --platform <p> [--arch <a>] [--installer-type <t>] [--identifier <id>] [--name <n>] [--min-os <v>] [--sort-order <n>] [--published=<bool>]\n", verb)
		return nil
	}
	pos, in, rawPlat, err := parseVariantFlags("variant "+verb, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: fmt.Sprintf("usage: fenfa variant %s <product-id-or-slug> --platform <platform>", verb)}
	}
	if in.Platform = NormalizePlatform(rawPlat); in.Platform == "" {
		return &UsageError{Code: "INVALID_PLATFORM", Message: "--platform must be one of: ios, android, macos, windows, linux"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	if idempotent {
		detail, err := c.GetProduct(ctx, pos[0])
		if err != nil {
			return err
		}
		if m := MatchVariant(detail.Variants, ArtifactSpec{Platform: in.Platform, Arch: in.Arch, InstallerType: in.InstallerType}); m != nil {
			return a.emit(map[string]any{"created": false, "variant": m}, "Variant already exists: %s (%s/%s)\n", m.ID, m.Platform, valueOrDash(m.Arch))
		}
	}
	v, err := c.CreateVariant(ctx, pos[0], in)
	if err != nil {
		return err
	}
	return a.emit(map[string]any{"created": true, "variant": v}, "Created variant %s (%s/%s)\n", v.ID, v.Platform, valueOrDash(v.Arch))
}

func (a *App) runVariantUpdate(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa variant update <variant-id> [--platform <p>] [--arch <a>] [--installer-type <t>] [--identifier <id>] [--name <n>] [--min-os <v>] [--sort-order <n>] [--published=<bool>]")
		return nil
	}
	pos, in, rawPlat, err := parseVariantFlags("variant update", args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa variant update <variant-id> [flags]"}
	}
	if rawPlat != "" {
		if in.Platform = NormalizePlatform(rawPlat); in.Platform == "" {
			return &UsageError{Code: "INVALID_PLATFORM", Message: "unsupported platform " + rawPlat}
		}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	v, err := c.UpdateVariant(ctx, pos[0], in)
	if err != nil {
		return err
	}
	return a.emit(map[string]any{"variant": v}, "Updated variant %s (%s/%s)\n", v.ID, v.Platform, valueOrDash(v.Arch))
}

func (a *App) runVariantStats(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa variant stats <variant-id>")
		return nil
	}
	pos, err := parseFlagsInterspersed(flag.NewFlagSet("variant stats", flag.ContinueOnError), args)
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
	rows := make([][]any, 0, len(stats.Releases))
	for _, r := range stats.Releases {
		rows = append(rows, []any{r.ID, valueOrDash(r.Version), r.Build, valueOrDash(r.Channel), r.DownloadCount, r.CreatedAt.Format("2006-01-02 15:04")})
	}
	return a.emitTable(nil, "No releases found.", "RELEASE ID\tVERSION\tBUILD\tCHANNEL\tDOWNLOADS\tCREATED", rows, "%s\t%s\t%d\t%s\t%d\t%s")
}

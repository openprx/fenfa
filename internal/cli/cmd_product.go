package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) confirmDelete(args []string, name, usage string, del func(*client.Client, string) error) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: "+usage)
		return nil
	}
	fs := flag.NewFlagSet(name+" delete", flag.ContinueOnError)
	yes, force := fs.Bool("yes", false, ""), fs.Bool("force", false, "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: " + usage}
	}
	if !*yes && !*force {
		return &UsageError{Code: "CONFIRMATION_REQUIRED", Message: "destructive action requires --yes flag"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	if err := del(c, pos[0]); err != nil {
		return err
	}
	return a.emit(map[string]any{"deleted": pos[0]}, "Deleted %s %s\n", name, pos[0])
}

func (a *App) runProduct(ctx context.Context, args []string) error {
	return a.dispatch(args, "product", "fenfa product <list|get|create|update|publish|unpublish|delete> [flags]", map[string]func([]string) error{
		"list":      func(r []string) error { return a.runProductList(ctx, r) },
		"ls":        func(r []string) error { return a.runProductList(ctx, r) },
		"get":       func(r []string) error { return a.runProductGet(ctx, r) },
		"show":      func(r []string) error { return a.runProductGet(ctx, r) },
		"create":    func(r []string) error { return a.runProductCreate(ctx, r) },
		"update":    func(r []string) error { return a.runProductUpdate(ctx, r) },
		"publish":   func(r []string) error { return a.runProductSetPublished(ctx, r, true) },
		"unpublish": func(r []string) error { return a.runProductSetPublished(ctx, r, false) },
		"delete": func(r []string) error {
			return a.confirmDelete(r, "product", "fenfa product delete <id|slug> --yes", func(c *client.Client, id string) error { return c.DeleteProduct(ctx, id) })
		},
		"rm": func(r []string) error {
			return a.confirmDelete(r, "product", "fenfa product delete <id|slug> --yes", func(c *client.Client, id string) error { return c.DeleteProduct(ctx, id) })
		},
	})
}

func (a *App) runProductList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa product list [--q <q>] [--published all|true|false] [--limit <n>] [--offset <n>]")
		return nil
	}
	fs := flag.NewFlagSet("product list", flag.ContinueOnError)
	query, published, limit, offset := fs.String("q", "", ""), fs.String("published", "all", ""), fs.Int("limit", 200, ""), fs.Int("offset", 0, "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	data, err := c.ListProducts(ctx, client.ListProductsOptions{Query: *query, Published: *published, Limit: *limit, Offset: *offset})
	if err != nil {
		return err
	}
	rows := make([][]any, 0, len(data.Items))
	for _, p := range data.Items {
		latest := valueOrDash(p.LatestVersion)
		if p.LatestVersion != "" && p.LatestBuild > 0 {
			latest = fmt.Sprintf("%s (%d)", p.LatestVersion, p.LatestBuild)
		}
		rows = append(rows, []any{p.ID, p.Slug, p.Name, p.Published, valueOrDash(strings.Join(p.Platforms, ",")), latest, p.Downloads})
	}
	return a.emitTable(data, "No products found.", "ID\tSLUG\tNAME\tPUBLISHED\tPLATFORMS\tLATEST\tDOWNLOADS", rows, "%s\t%s\t%s\t%v\t%s\t%s\t%d")
}

func (a *App) runProductGet(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa product get <id|slug>")
		return nil
	}
	pos, err := parseFlagsInterspersed(flag.NewFlagSet("product get", flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa product get <id|slug>"}
	}
	c, res, err := a.newClient(true)
	if err != nil {
		return err
	}
	detail, err := c.GetProduct(ctx, pos[0])
	if err != nil {
		return err
	}
	pageURL := res.Server + "/products/" + detail.Product.Slug
	if a.Global.JSON {
		a.writeJSON(map[string]any{"product": detail.Product, "variants": detail.Variants, "page_url": pageURL})
		return nil
	}
	p := detail.Product
	fmt.Fprintf(a.Stdout, "%s (%s)\nID:        %s\nPublished: %v\nPage URL:  %s\n", p.Name, p.Slug, p.ID, p.Published, pageURL)
	if p.Description != "" {
		fmt.Fprintf(a.Stdout, "Desc:      %s\n", p.Description)
	}
	fmt.Fprintf(a.Stdout, "\nVariants (%d):\n", len(detail.Variants))
	rows := make([][]any, 0, len(detail.Variants))
	for _, v := range detail.Variants {
		latest := "-"
		if len(v.Releases) > 0 {
			latest = fmt.Sprintf("%s (%d) [%s]", valueOrDash(v.Releases[0].Version), v.Releases[0].Build, v.Releases[0].ID)
		}
		rows = append(rows, []any{v.ID, v.Platform, valueOrDash(v.Arch), valueOrDash(v.InstallerType), len(v.Releases), latest})
	}
	return a.emitTable(nil, "  (none)", "VARIANT ID\tPLATFORM\tARCH\tTYPE\tRELEASES\tLATEST", rows, "%s\t%s\t%s\t%s\t%d\t%s")
}

func (a *App) runProductCreate(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa product create --name <name> [--slug <slug>] [--description <text>] [--published] [--if-not-exists]")
		return nil
	}
	fs := flag.NewFlagSet("product create", flag.ContinueOnError)
	name, slug, ifNotExists := fs.String("name", "", ""), fs.String("slug", "", ""), fs.Bool("if-not-exists", false, "")
	var desc optionalStringFlag
	var published optionalBoolFlag
	fs.Var(&desc, "description", "")
	fs.Var(&published, "published", "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return &UsageError{Code: "MISSING_NAME", Message: "--name is required"}
	}
	c, res, err := a.newClient(true)
	if err != nil {
		return err
	}
	if *ifNotExists && strings.TrimSpace(*slug) != "" {
		if ex, err := c.GetProduct(ctx, strings.TrimSpace(*slug)); err == nil {
			u := res.Server + "/products/" + ex.Product.Slug
			return a.emit(map[string]any{"created": false, "product": ex.Product, "page_url": u}, "Product already exists: %s (%s) — %s\n", ex.Product.ID, ex.Product.Slug, u)
		}
	}
	pub := published.set && published.value
	in := client.ProductCreateInput{Name: strings.TrimSpace(*name), Slug: strings.TrimSpace(*slug), Published: &pub}
	if desc.set {
		in.Description = &desc.value
	}
	p, err := c.CreateProduct(ctx, in)
	if err != nil {
		return err
	}
	u := res.Server + "/products/" + p.Slug
	return a.emit(map[string]any{"created": true, "product": p, "page_url": u}, "Created product %s (%s)\nPage URL: %s\n", p.ID, p.Slug, u)
}

func (a *App) runProductUpdate(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa product update <id|slug> [--name <n>] [--slug <s>] [--description <d>] [--published=<bool>]")
		return nil
	}
	fs := flag.NewFlagSet("product update", flag.ContinueOnError)
	name, slug := fs.String("name", "", ""), fs.String("slug", "", "")
	var desc optionalStringFlag
	var published optionalBoolFlag
	fs.Var(&desc, "description", "")
	fs.Var(&published, "published", "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa product update <id|slug> [flags]"}
	}
	in := client.ProductUpdateInput{Name: strings.TrimSpace(*name), Slug: strings.TrimSpace(*slug)}
	if desc.set {
		in.Description = &desc.value
	}
	if published.set {
		in.Published = &published.value
	}
	if in.Name == "" && in.Slug == "" && in.Description == nil && in.Published == nil {
		return &UsageError{Code: "NO_UPDATES", Message: "specify at least one field to update (--name, --slug, --description, --published)"}
	}
	c, res, err := a.newClient(true)
	if err != nil {
		return err
	}
	p, err := c.UpdateProduct(ctx, pos[0], in)
	if err != nil {
		return err
	}
	return a.emit(map[string]any{"product": p, "page_url": res.Server + "/products/" + p.Slug}, "Updated product %s (%s) — published=%v\n", p.ID, p.Slug, p.Published)
}

func (a *App) runProductSetPublished(ctx context.Context, args []string, published bool) error {
	verb := "publish"
	if !published {
		verb = "unpublish"
	}
	if a.Global.Help {
		fmt.Fprintf(a.Stdout, "Usage: fenfa product %s <id|slug>\n", verb)
		return nil
	}
	pos, err := parseFlagsInterspersed(flag.NewFlagSet("product "+verb, flag.ContinueOnError), args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: fmt.Sprintf("usage: fenfa product %s <id|slug>", verb)}
	}
	c, res, err := a.newClient(true)
	if err != nil {
		return err
	}
	p, err := c.UpdateProduct(ctx, pos[0], client.ProductUpdateInput{Published: &published})
	if err != nil {
		return err
	}
	u := res.Server + "/products/" + p.Slug
	return a.emit(map[string]any{"product": p, "page_url": u}, "Product %s (%s) published=%v\nPage URL: %s\n", p.ID, p.Slug, p.Published, u)
}

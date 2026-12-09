package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runProduct(ctx context.Context, args []string) error {
	if len(args) == 0 {
		a.printProductHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return a.runProductList(ctx, rest)
	case "get", "show":
		return a.runProductGet(ctx, rest)
	case "create":
		return a.runProductCreate(ctx, rest)
	case "update":
		return a.runProductUpdate(ctx, rest)
	case "publish":
		return a.runProductSetPublished(ctx, rest, true)
	case "unpublish":
		return a.runProductSetPublished(ctx, rest, false)
	case "delete", "rm":
		return a.runProductDelete(ctx, rest)
	default:
		if a.Global.Help {
			a.printProductHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown product subcommand %q", sub)}
	}
}

func (a *App) printProductHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa product <subcommand> [flags]

Manage Fenfa products (accepts either product ID or slug).

Subcommands:
  list        List products (--q, --published all|true|false, --limit, --offset)
  get         Get product details including variants and releases
  create      Create a new product (--name, --slug, --description, --published)
  update      Update product metadata (--name, --slug, --description, --published)
  publish     Make a product publicly visible on its install page
  unpublish   Hide a product from its public install page
  delete      Delete a product and all variants/releases (--yes required)
`)
}

func (a *App) runProductList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa product list [flags]

Flags:
  --q <query>              Filter by name or slug
  --published <state>      all | true | false (default: all)
  --limit <n>              Max results (default: 200)
  --offset <n>             Offset for pagination
`)
		return nil
	}
	fs := flag.NewFlagSet("product list", flag.ContinueOnError)
	query := fs.String("q", "", "search query")
	published := fs.String("published", "all", "published filter")
	limit := fs.Int("limit", 200, "limit")
	offset := fs.Int("offset", 0, "offset")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	data, err := c.ListProducts(ctx, client.ListProductsOptions{
		Query:     *query,
		Published: *published,
		Limit:     *limit,
		Offset:    *offset,
	})
	if err != nil {
		return err
	}

	if a.Global.JSON {
		a.writeJSON(data)
		return nil
	}
	if len(data.Items) == 0 {
		fmt.Fprintln(a.Stdout, "No products found.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "ID\tSLUG\tNAME\tPUBLISHED\tPLATFORMS\tLATEST\tDOWNLOADS")
	for _, p := range data.Items {
		latest := "-"
		if p.LatestVersion != "" {
			latest = p.LatestVersion
			if p.LatestBuild > 0 {
				latest = fmt.Sprintf("%s (%d)", p.LatestVersion, p.LatestBuild)
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%s\t%s\t%d\n",
			p.ID, p.Slug, p.Name, p.Published, valueOrDash(strings.Join(p.Platforms, ",")), latest, p.Downloads)
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runProductGet(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa product get <id|slug>\n")
		return nil
	}
	fs := flag.NewFlagSet("product get", flag.ContinueOnError)
	pos, err := parseFlagsInterspersed(fs, args)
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

	pageURL := fmt.Sprintf("%s/products/%s", res.Server, detail.Product.Slug)
	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"product":  detail.Product,
			"variants": detail.Variants,
			"page_url": pageURL,
		})
		return nil
	}

	p := detail.Product
	fmt.Fprintf(a.Stdout, "%s (%s)\n", p.Name, p.Slug)
	fmt.Fprintf(a.Stdout, "ID:        %s\n", p.ID)
	fmt.Fprintf(a.Stdout, "Published: %v\n", p.Published)
	fmt.Fprintf(a.Stdout, "Page URL:  %s\n", pageURL)
	if p.Description != "" {
		fmt.Fprintf(a.Stdout, "Desc:      %s\n", p.Description)
	}
	fmt.Fprintf(a.Stdout, "\nVariants (%d):\n", len(detail.Variants))
	if len(detail.Variants) == 0 {
		fmt.Fprintln(a.Stdout, "  (none)")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "VARIANT ID\tPLATFORM\tARCH\tTYPE\tRELEASES\tLATEST")
	for _, v := range detail.Variants {
		latest := "-"
		if len(v.Releases) > 0 {
			r := v.Releases[0]
			latest = fmt.Sprintf("%s (%d) [%s]", valueOrDash(r.Version), r.Build, r.ID)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n",
			v.ID, v.Platform, valueOrDash(v.Arch), valueOrDash(v.InstallerType), len(v.Releases), latest)
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runProductCreate(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa product create --name <name> [flags]

Flags:
  --name <name>          Product display name (required)
  --slug <slug>          URL slug (optional; auto-generated from name if omitted)
  --description <text>   Product description
  --published            Publish immediately (default: false)
  --if-not-exists        Idempotent: return existing product if slug already exists
`)
		return nil
	}
	fs := flag.NewFlagSet("product create", flag.ContinueOnError)
	name := fs.String("name", "", "product name")
	slug := fs.String("slug", "", "product slug")
	var desc optionalStringFlag
	fs.Var(&desc, "description", "product description")
	var published optionalBoolFlag
	fs.Var(&published, "published", "publish immediately")
	ifNotExists := fs.Bool("if-not-exists", false, "return existing product if slug exists")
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
		if existing, err := c.GetProduct(ctx, strings.TrimSpace(*slug)); err == nil {
			pageURL := fmt.Sprintf("%s/products/%s", res.Server, existing.Product.Slug)
			if a.Global.JSON {
				a.writeJSON(map[string]any{
					"created":  false,
					"product":  existing.Product,
					"page_url": pageURL,
				})
				return nil
			}
			fmt.Fprintf(a.Stdout, "Product already exists: %s (%s) — %s\n", existing.Product.ID, existing.Product.Slug, pageURL)
			return nil
		}
	}

	pub := false
	if published.set {
		pub = published.value
	}
	in := client.ProductCreateInput{
		Name:      strings.TrimSpace(*name),
		Slug:      strings.TrimSpace(*slug),
		Published: &pub,
	}
	if desc.set {
		in.Description = &desc.value
	}

	product, err := c.CreateProduct(ctx, in)
	if err != nil {
		return err
	}
	pageURL := fmt.Sprintf("%s/products/%s", res.Server, product.Slug)
	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"created":  true,
			"product":  product,
			"page_url": pageURL,
		})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Created product %s (%s)\nPage URL: %s\n", product.ID, product.Slug, pageURL)
	return nil
}

func (a *App) runProductUpdate(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa product update <id|slug> [flags]

Flags:
  --name <name>          New product name
  --slug <slug>          New URL slug
  --description <text>   New description (pass "" to clear)
  --published=<bool>     Set published status (true or false)
`)
		return nil
	}
	fs := flag.NewFlagSet("product update", flag.ContinueOnError)
	name := fs.String("name", "", "product name")
	slug := fs.String("slug", "", "product slug")
	var desc optionalStringFlag
	fs.Var(&desc, "description", "product description")
	var published optionalBoolFlag
	fs.Var(&published, "published", "published state")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa product update <id|slug> [flags]"}
	}

	in := client.ProductUpdateInput{
		Name: strings.TrimSpace(*name),
		Slug: strings.TrimSpace(*slug),
	}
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
	product, err := c.UpdateProduct(ctx, pos[0], in)
	if err != nil {
		return err
	}
	pageURL := fmt.Sprintf("%s/products/%s", res.Server, product.Slug)
	if a.Global.JSON {
		a.writeJSON(map[string]any{"product": product, "page_url": pageURL})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Updated product %s (%s) — published=%v\n", product.ID, product.Slug, product.Published)
	return nil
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
	fs := flag.NewFlagSet("product "+verb, flag.ContinueOnError)
	pos, err := parseFlagsInterspersed(fs, args)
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
	product, err := c.UpdateProduct(ctx, pos[0], client.ProductUpdateInput{Published: &published})
	if err != nil {
		return err
	}
	pageURL := fmt.Sprintf("%s/products/%s", res.Server, product.Slug)
	if a.Global.JSON {
		a.writeJSON(map[string]any{"product": product, "page_url": pageURL})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Product %s (%s) published=%v\nPage URL: %s\n", product.ID, product.Slug, product.Published, pageURL)
	return nil
}

func (a *App) runProductDelete(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa product delete <id|slug> --yes\n\nPermanently deletes a product, all its variants, and all its releases.\n")
		return nil
	}
	fs := flag.NewFlagSet("product delete", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "confirm deletion")
	force := fs.Bool("force", false, "alias for --yes")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa product delete <id|slug> --yes"}
	}
	if !*yes && !*force {
		return &UsageError{Code: "CONFIRMATION_REQUIRED", Message: "destructive action requires --yes flag"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	if err := c.DeleteProduct(ctx, pos[0]); err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"deleted": pos[0]})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Deleted product %s\n", pos[0])
	return nil
}

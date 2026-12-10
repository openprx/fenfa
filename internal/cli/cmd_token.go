package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runToken(ctx context.Context, args []string) error {
	del := func(r []string) error {
		return a.confirmDelete(r, "token", "fenfa token delete <token-id> --yes", func(c *client.Client, id string) error { return c.DeleteToken(ctx, id) })
	}
	return a.dispatch(args, "token", "fenfa token <list|create|update|rotate|delete> [flags]", map[string]func([]string) error{
		"list": func(r []string) error { return a.runTokenList(ctx) }, "ls": func(r []string) error { return a.runTokenList(ctx) },
		"create": func(r []string) error { return a.runTokenSave(ctx, r, true) },
		"update": func(r []string) error { return a.runTokenSave(ctx, r, false) },
		"rotate": func(r []string) error { return a.runTokenRotate(ctx, r) },
		"delete": del, "rm": del, "revoke": del,
	})
}

// runTokenRotate replaces a token's secret. The old secret stops working at
// once, so it needs --yes like delete.
func (a *App) runTokenRotate(ctx context.Context, args []string) error {
	usage := "fenfa token rotate <token-id> --yes"
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: "+usage)
		return nil
	}
	fs := flag.NewFlagSet("token rotate", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: " + usage}
	}
	if !*yes {
		return &UsageError{Code: "CONFIRMATION_REQUIRED", Message: "rotating invalidates the current token at once; pass --yes"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	t, err := c.RotateToken(ctx, pos[0])
	if err != nil {
		return err
	}
	return a.emit(t, "Rotated token %s for %s; the old token no longer works.\n\n  %s\n\n%s\n", t.ID, t.Name, t.Token, tokenCopyHint(*t))
}

// tokenCopyHint says whether the plaintext can be copied again later.
func tokenCopyHint(t client.AccessToken) string {
	if t.Copyable {
		return "Admins can copy it again from the admin console's Tokens page."
	}
	return "Copy it now: it is shown only once."
}

func tokenProductNames(t client.AccessToken) string {
	names := make([]string, 0, len(t.Products))
	for _, p := range t.Products {
		names = append(names, p.Slug)
	}
	return valueOrDash(strings.Join(names, ","))
}

func (a *App) runTokenList(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa token list [--json]")
		return nil
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	items, err := c.ListTokens(ctx)
	if err != nil {
		return err
	}
	rows := make([][]any, 0, len(items))
	for _, t := range items {
		rows = append(rows, []any{t.ID, t.Name, t.TokenPrefix + "…", tokenProductNames(t), t.CreatedAt.Format("2006-01-02")})
	}
	return a.emitTable(map[string]any{"items": items}, "No personal tokens.", "ID\tNAME\tTOKEN\tPRODUCTS\tCREATED", rows, "%s\t%s\t%s\t%s\t%s")
}

// runTokenSave creates a token, or updates the token named by the first argument.
// --products takes comma-separated product IDs or slugs and replaces all grants.
func (a *App) runTokenSave(ctx context.Context, args []string, create bool) error {
	usage := "fenfa token update <token-id> [--name <person>] [--products <id|slug,...>]  (--products \"\" removes all products)"
	if create {
		usage = "fenfa token create --name <person> [--products <id|slug,...>]"
	}
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: "+usage)
		return nil
	}
	fs := flag.NewFlagSet("token save", flag.ContinueOnError)
	var name, products optionalStringFlag
	fs.Var(&name, "name", "")
	fs.Var(&products, "products", "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if (create && (len(pos) != 0 || !name.set)) || (!create && (len(pos) != 1 || (!name.set && !products.set))) {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: " + usage}
	}
	var in client.AccessTokenInput
	if name.set {
		in.Name = &name.value
	}
	if products.set {
		ids := []string{}
		for _, p := range strings.Split(products.value, ",") {
			if p = strings.TrimSpace(p); p != "" {
				ids = append(ids, p)
			}
		}
		in.ProductIDs = &ids
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	if !create {
		t, err := c.UpdateToken(ctx, pos[0], in)
		if err != nil {
			return err
		}
		return a.emit(t, "Updated token %s (%s): products=%s\n", t.ID, t.Name, tokenProductNames(*t))
	}
	t, err := c.CreateToken(ctx, in)
	if err != nil {
		return err
	}
	return a.emit(t, "Created token %s for %s (products=%s)\n\n  %s\n\n%s The holder signs in with `fenfa auth login --token-stdin`.\n",
		t.ID, t.Name, tokenProductNames(*t), t.Token, tokenCopyHint(*t))
}

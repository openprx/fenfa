package cli

import (
	"context"
	"flag"
	"fmt"
	"net/url"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runEvent(ctx context.Context, args []string) error {
	if len(args) == 0 {
		a.printEventHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return a.runEventList(ctx, rest)
	case "export":
		return a.runEventExport(ctx, rest)
	default:
		if a.Global.Help {
			a.printEventHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown event subcommand %q", sub)}
	}
}

func (a *App) printEventHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa event <subcommand> [flags]

Query and export Fenfa distribution events and release records.

Subcommands:
  list     Query distribution events (--type, --variant, --release, --from, --to, --limit, --offset)
  export   Export CSV (--kind events|releases|devices, --out <file>, --type, --variant, --release, --from, --to)
`)
}

func (a *App) runEventList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa event list [flags]

Flags:
  --type <t>          visit | click | download | upload
  --variant <id>      Filter by variant ID
  --release <id>      Filter by release ID
  --from <YYYY-MM-DD> Start date
  --to <YYYY-MM-DD>   End date
  --limit <n>         Max items (default: 100)
  --offset <n>        Pagination offset
`)
		return nil
	}
	fs := flag.NewFlagSet("event list", flag.ContinueOnError)
	evType := fs.String("type", "", "event type")
	variantID := fs.String("variant", "", "variant ID")
	releaseID := fs.String("release", "", "release ID")
	from := fs.String("from", "", "from date")
	to := fs.String("to", "", "to date")
	limit := fs.Int("limit", 100, "limit")
	offset := fs.Int("offset", 0, "offset")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	data, err := c.ListEvents(ctx, client.ListEventsOptions{
		Type:      *evType,
		VariantID: *variantID,
		ReleaseID: *releaseID,
		From:      *from,
		To:        *to,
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
		fmt.Fprintln(a.Stdout, "No events found.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "TIME\tTYPE\tVARIANT\tRELEASE\tIP")
	for _, ev := range data.Items {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			ev.Ts.Format("2006-01-02 15:04:05"), ev.Type, valueOrDash(ev.VariantID), valueOrDash(ev.ReleaseID), valueOrDash(ev.IP))
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runEventExport(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa event export [flags]

Flags:
  --kind <k>          events | releases | devices (default: events)
  --out <file>        Output file path (defaults to stdout)
  --type <t>          Filter event type (for events)
  --variant <id>      Filter by variant ID
  --release <id>      Filter by release ID
  --from <YYYY-MM-DD> Start date
  --to <YYYY-MM-DD>   End date
`)
		return nil
	}
	fs := flag.NewFlagSet("event export", flag.ContinueOnError)
	kind := fs.String("kind", "events", "export kind")
	outPath := fs.String("out", "", "output file")
	evType := fs.String("type", "", "event type")
	variantID := fs.String("variant", "", "variant ID")
	releaseID := fs.String("release", "", "release ID")
	from := fs.String("from", "", "from date")
	to := fs.String("to", "", "to date")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	params := url.Values{}
	if *evType != "" {
		params.Set("type", *evType)
	}
	if *variantID != "" {
		params.Set("variant_id", *variantID)
	}
	if *releaseID != "" {
		params.Set("release_id", *releaseID)
	}
	if *from != "" {
		params.Set("from", *from)
	}
	if *to != "" {
		params.Set("to", *to)
	}
	return a.exportCSVToTarget(ctx, *kind, params, *outPath)
}

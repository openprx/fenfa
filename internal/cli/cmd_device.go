package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runDevice(ctx context.Context, args []string) error {
	if len(args) == 0 {
		a.printDeviceHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return a.runDeviceList(ctx, rest)
	case "register":
		return a.runDeviceRegister(ctx, rest)
	case "apple-status":
		return a.runDeviceAppleStatus(ctx)
	case "apple-list":
		return a.runDeviceAppleList(ctx)
	case "export":
		return a.runDeviceExport(ctx, rest)
	default:
		if a.Global.Help {
			a.printDeviceHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown device subcommand %q", sub)}
	}
}

func (a *App) printDeviceHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa device <subcommand> [flags]

Manage bound iOS UDID devices and Apple Developer Portal registration.

Subcommands:
  list           List bound iOS devices (--variant, --q, --from, --to, --limit, --offset)
  register       Register one, multiple, or --all-unregistered devices to Apple Developer Portal
  apple-status   Check Apple Developer API configuration & connectivity
  apple-list     List devices registered in Apple Developer Portal
  export         Export iOS devices as CSV (--out <file>, --variant, --from, --to)
`)
}

func (a *App) runDeviceList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa device list [flags]

Flags:
  --variant <id>     Filter by iOS variant ID
  --q <query>        Search UDID, device name, model, or OS version
  --from <YYYY-MM-DD>
  --to <YYYY-MM-DD>
  --unregistered     Only show devices not yet registered to Apple
  --limit <n>        Max rows (default: 100)
  --offset <n>       Pagination offset
`)
		return nil
	}
	fs := flag.NewFlagSet("device list", flag.ContinueOnError)
	variantID := fs.String("variant", "", "variant ID")
	query := fs.String("q", "", "search query")
	from := fs.String("from", "", "from date")
	to := fs.String("to", "", "to date")
	onlyUnreg := fs.Bool("unregistered", false, "only unregistered devices")
	limit := fs.Int("limit", 100, "limit")
	offset := fs.Int("offset", 0, "offset")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	data, err := c.ListDevices(ctx, client.ListDevicesOptions{
		VariantID: *variantID,
		Query:     *query,
		From:      *from,
		To:        *to,
		Limit:     *limit,
		Offset:    *offset,
	})
	if err != nil {
		return err
	}
	if *onlyUnreg {
		filtered := make([]client.IOSDevice, 0, len(data.Items))
		for _, d := range data.Items {
			if !d.AppleRegistered {
				filtered = append(filtered, d)
			}
		}
		data.Items = filtered
		data.Total = int64(len(filtered))
	}

	if a.Global.JSON {
		a.writeJSON(data)
		return nil
	}
	if len(data.Items) == 0 {
		fmt.Fprintln(a.Stdout, "No iOS devices found.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "ID\tUDID\tNAME\tMODEL\tOS\tAPPLE")
	for _, d := range data.Items {
		appleState := "pending"
		if d.AppleRegistered {
			appleState = "registered"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			d.ID, d.UDID, valueOrDash(d.DeviceName), valueOrDash(d.Model), valueOrDash(d.OSVersion), appleState)
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runDeviceRegister(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa device register [device-ids...] [--all-unregistered] [--variant <id>]

Register one or more iOS devices with Apple Developer Portal.
Pass explicit device IDs or --all-unregistered to batch-register all pending devices.
`)
		return nil
	}
	fs := flag.NewFlagSet("device register", flag.ContinueOnError)
	allUnreg := fs.Bool("all-unregistered", false, "register all unregistered devices")
	variantID := fs.String("variant", "", "limit --all-unregistered to a specific iOS variant")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}

	ids := append([]string(nil), pos...)
	if *allUnreg {
		list, err := c.ListDevices(ctx, client.ListDevicesOptions{
			VariantID: *variantID,
			Limit:     1000,
		})
		if err != nil {
			return err
		}
		for _, d := range list.Items {
			if !d.AppleRegistered {
				ids = append(ids, d.ID)
			}
		}
		if len(ids) == 0 {
			if a.Global.JSON {
				a.writeJSON(map[string]any{"success_count": 0, "fail_count": 0, "results": []any{}, "message": "no unregistered devices"})
				return nil
			}
			fmt.Fprintln(a.Stdout, "No unregistered devices found.")
			return nil
		}
	}

	if len(ids) == 0 {
		return &UsageError{Code: "INVALID_ARGS", Message: "provide at least one device ID or --all-unregistered"}
	}

	if len(ids) == 1 && !*allUnreg {
		res, err := c.RegisterDevice(ctx, ids[0])
		if err != nil {
			return err
		}
		if a.Global.JSON {
			a.writeJSON(res)
			return nil
		}
		fmt.Fprintf(a.Stdout, "Registered device %s: %v\n", ids[0], res["message"])
		return nil
	}

	res, err := c.BatchRegisterDevices(ctx, ids)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(res)
	} else {
		fmt.Fprintf(a.Stdout, "Batch register complete: %d succeeded, %d failed\n", res.SuccessCount, res.FailCount)
		tw := a.newTabWriter()
		fmt.Fprintln(tw, "STATUS\tDEVICE ID\tAPPLE ID\tDETAIL")
		for _, item := range res.Results {
			status := "OK"
			detail := item.Message
			if !item.Success {
				status = "FAIL"
				detail = item.Error
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", status, item.DeviceID, valueOrDash(item.AppleDeviceID), detail)
		}
		_ = tw.Flush()
	}

	if res.FailCount > 0 && res.SuccessCount > 0 {
		return &PartialError{Code: "PARTIAL_REGISTER", Message: fmt.Sprintf("%d device(s) failed to register", res.FailCount)}
	}
	if res.FailCount > 0 {
		return &client.APIError{StatusCode: 500, Code: "REGISTER_FAILED", Message: fmt.Sprintf("all %d device(s) failed to register", res.FailCount)}
	}
	return nil
}

func (a *App) runDeviceAppleStatus(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa device apple-status\n")
		return nil
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	st, err := c.AppleStatus(ctx)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(st)
		return nil
	}
	fmt.Fprintf(a.Stdout, "Configured: %v\nConnected:  %v\nMessage:    %s\n", st.Configured, st.Connected, st.Message)
	return nil
}

func (a *App) runDeviceAppleList(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa device apple-list\n")
		return nil
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	devices, err := c.AppleListDevices(ctx)
	if err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"items": devices, "total": len(devices)})
		return nil
	}
	if len(devices) == 0 {
		fmt.Fprintln(a.Stdout, "No Apple Developer Portal devices found.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "ID\tUDID\tNAME\tSTATUS")
	for _, d := range devices {
		fmt.Fprintf(tw, "%v\t%v\t%v\t%v\n", d["id"], d["udid"], d["name"], d["status"])
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runDeviceExport(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa device export [--out <file>] [--variant <id>] [--from YYYY-MM-DD] [--to YYYY-MM-DD]
`)
		return nil
	}
	fs := flag.NewFlagSet("device export", flag.ContinueOnError)
	outPath := fs.String("out", "", "output file path (defaults to stdout)")
	variantID := fs.String("variant", "", "variant ID")
	from := fs.String("from", "", "from date")
	to := fs.String("to", "", "to date")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	params := url.Values{}
	if *variantID != "" {
		params.Set("variant_id", *variantID)
	}
	if *from != "" {
		params.Set("from", *from)
	}
	if *to != "" {
		params.Set("to", *to)
	}
	return a.exportCSVToTarget(ctx, "devices", params, *outPath)
}

func (a *App) exportCSVToTarget(ctx context.Context, kind string, params url.Values, outPath string) error {
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	var dst io.Writer = a.Stdout
	var f *os.File
	if outPath != "" {
		f, err = os.Create(outPath)
		if err != nil {
			return fmt.Errorf("create %s: %w", outPath, err)
		}
		defer f.Close()
		dst = f
	}
	if err := c.ExportCSV(ctx, kind, params, dst); err != nil {
		return err
	}
	if outPath != "" {
		if a.Global.JSON {
			a.writeJSON(map[string]any{"kind": kind, "path": outPath})
			return nil
		}
		fmt.Fprintf(a.Stdout, "Exported %s CSV to %s\n", kind, outPath)
	}
	return nil
}

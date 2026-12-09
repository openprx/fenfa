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
	return a.dispatch(args, "device", "fenfa device <list|register|apple-status|apple-list|export> [flags]", map[string]func([]string) error{
		"list":         func(r []string) error { return a.runDeviceList(ctx, r) },
		"ls":           func(r []string) error { return a.runDeviceList(ctx, r) },
		"register":     func(r []string) error { return a.runDeviceRegister(ctx, r) },
		"apple-status": func([]string) error { return a.runDeviceAppleStatus(ctx) },
		"apple-list":   func([]string) error { return a.runDeviceAppleList(ctx) },
		"export":       func(r []string) error { return a.runDeviceExport(ctx, r) },
	})
}

func (a *App) runDeviceList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa device list [--variant <id>] [--q <q>] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--unregistered] [--limit <n>] [--offset <n>]")
		return nil
	}
	fs := flag.NewFlagSet("device list", flag.ContinueOnError)
	variantID, query, from, to := fs.String("variant", "", ""), fs.String("q", "", ""), fs.String("from", "", ""), fs.String("to", "", "")
	onlyUnreg, limit, offset := fs.Bool("unregistered", false, ""), fs.Int("limit", 100, ""), fs.Int("offset", 0, "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	data, err := c.ListDevices(ctx, client.ListDevicesOptions{VariantID: *variantID, Query: *query, From: *from, To: *to, Limit: *limit, Offset: *offset})
	if err != nil {
		return err
	}
	if *onlyUnreg {
		var f []client.IOSDevice
		for _, d := range data.Items {
			if !d.AppleRegistered {
				f = append(f, d)
			}
		}
		data.Items, data.Total = f, int64(len(f))
	}
	rows := make([][]any, 0, len(data.Items))
	for _, d := range data.Items {
		st := "pending"
		if d.AppleRegistered {
			st = "registered"
		}
		rows = append(rows, []any{d.ID, d.UDID, valueOrDash(d.DeviceName), valueOrDash(d.Model), valueOrDash(d.OSVersion), st})
	}
	return a.emitTable(data, "No iOS devices found.", "ID\tUDID\tNAME\tMODEL\tOS\tAPPLE", rows, "%s\t%s\t%s\t%s\t%s\t%s")
}

func (a *App) runDeviceRegister(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa device register [device-ids...] [--all-unregistered] [--variant <id>]")
		return nil
	}
	fs := flag.NewFlagSet("device register", flag.ContinueOnError)
	allUnreg, variantID := fs.Bool("all-unregistered", false, ""), fs.String("variant", "", "")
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
		list, err := c.ListDevices(ctx, client.ListDevicesOptions{VariantID: *variantID, Limit: 1000})
		if err != nil {
			return err
		}
		for _, d := range list.Items {
			if !d.AppleRegistered {
				ids = append(ids, d.ID)
			}
		}
		if len(ids) == 0 {
			return a.emit(map[string]any{"success_count": 0, "fail_count": 0, "results": []any{}, "message": "no unregistered devices"}, "No unregistered devices found.\n")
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
		return a.emit(res, "Registered device %s: %v\n", ids[0], res["message"])
	}
	res, err := c.BatchRegisterDevices(ctx, ids)
	if err != nil {
		return err
	}
	if !a.Global.JSON {
		fmt.Fprintf(a.Stdout, "Batch register complete: %d succeeded, %d failed\n", res.SuccessCount, res.FailCount)
	}
	rows := make([][]any, 0, len(res.Results))
	for _, it := range res.Results {
		st, det := "OK", it.Message
		if !it.Success {
			st, det = "FAIL", it.Error
		}
		rows = append(rows, []any{st, it.DeviceID, valueOrDash(it.AppleDeviceID), det})
	}
	_ = a.emitTable(res, "", "STATUS\tDEVICE ID\tAPPLE ID\tDETAIL", rows, "%s\t%s\t%s\t%s")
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
		fmt.Fprintln(a.Stdout, "Usage: fenfa device apple-status")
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
	return a.emit(st, "Configured: %v\nConnected:  %v\nMessage:    %s\n", st.Configured, st.Connected, st.Message)
}

func (a *App) runDeviceAppleList(ctx context.Context) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa device apple-list")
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
	rows := make([][]any, 0, len(devices))
	for _, d := range devices {
		rows = append(rows, []any{d["id"], d["udid"], d["name"], d["status"]})
	}
	return a.emitTable(map[string]any{"items": devices, "total": len(devices)}, "No Apple Developer Portal devices found.", "ID\tUDID\tNAME\tSTATUS", rows, "%v\t%v\t%v\t%v")
}

func (a *App) runDeviceExport(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa device export [--out <file>] [--variant <id>] [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
		return nil
	}
	fs := flag.NewFlagSet("device export", flag.ContinueOnError)
	outPath, variantID, from, to := fs.String("out", "", ""), fs.String("variant", "", ""), fs.String("from", "", ""), fs.String("to", "", "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	return a.exportCSVToTarget(ctx, "devices", nonEmptyParams("variant_id", *variantID, "from", *from, "to", *to), *outPath)
}

func nonEmptyParams(pairs ...string) url.Values {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	return q
}

func (a *App) exportCSVToTarget(ctx context.Context, kind string, params url.Values, outPath string) error {
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	var dst io.Writer = a.Stdout
	if outPath != "" {
		f, err := os.Create(outPath)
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
		return a.emit(map[string]any{"kind": kind, "path": outPath}, "Exported %s CSV to %s\n", kind, outPath)
	}
	return nil
}

func (a *App) runEvent(ctx context.Context, args []string) error {
	list := func(r []string) error { return a.runEventList(ctx, r) }
	return a.dispatch(args, "event", "fenfa event <list|export> [flags]", map[string]func([]string) error{
		"list": list, "ls": list, "export": func(r []string) error { return a.runEventExport(ctx, r) },
	})
}

func (a *App) runEventList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa event list [--type <t>] [--variant <id>] [--release <id>] [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--limit <n>] [--offset <n>]")
		return nil
	}
	fs := flag.NewFlagSet("event list", flag.ContinueOnError)
	evType, variantID, releaseID := fs.String("type", "", ""), fs.String("variant", "", ""), fs.String("release", "", "")
	from, to, limit, offset := fs.String("from", "", ""), fs.String("to", "", ""), fs.Int("limit", 100, ""), fs.Int("offset", 0, "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	data, err := c.ListEvents(ctx, client.ListEventsOptions{Type: *evType, VariantID: *variantID, ReleaseID: *releaseID, From: *from, To: *to, Limit: *limit, Offset: *offset})
	if err != nil {
		return err
	}
	rows := make([][]any, 0, len(data.Items))
	for _, ev := range data.Items {
		rows = append(rows, []any{ev.Ts.Format("2006-01-02 15:04:05"), ev.Type, valueOrDash(ev.VariantID), valueOrDash(ev.ReleaseID), valueOrDash(ev.IP)})
	}
	return a.emitTable(data, "No events found.", "TIME\tTYPE\tVARIANT\tRELEASE\tIP", rows, "%s\t%s\t%s\t%s\t%s")
}

func (a *App) runEventExport(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa event export [--kind events|releases|devices] [--out <file>] [--type <t>] [--variant <id>] [--release <id>] [--from YYYY-MM-DD] [--to YYYY-MM-DD]")
		return nil
	}
	fs := flag.NewFlagSet("event export", flag.ContinueOnError)
	kind, outPath := fs.String("kind", "events", ""), fs.String("out", "", "")
	evType, variantID, releaseID, from, to := fs.String("type", "", ""), fs.String("variant", "", ""), fs.String("release", "", ""), fs.String("from", "", ""), fs.String("to", "", "")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		return err
	}
	return a.exportCSVToTarget(ctx, *kind, nonEmptyParams("type", *evType, "variant_id", *variantID, "release_id", *releaseID, "from", *from, "to", *to), *outPath)
}

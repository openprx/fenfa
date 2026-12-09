package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/openprx/fenfa/internal/client"
)

type GlobalOptions struct {
	JSON, Quiet, Help                                bool
	Server, Token, UploadServer, Profile, ConfigPath string
}

type App struct {
	Version, Commit string
	Stdin           io.Reader
	Stdout, Stderr  io.Writer
	Global          GlobalOptions
}

type UsageError struct{ Code, Message string }

func (e *UsageError) Error() string { return e.Message }

type PartialError struct{ Code, Message string }

func (e *PartialError) Error() string { return e.Message }

func NewApp(version, commit string) *App {
	return &App{Version: version, Commit: commit, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
}

func Execute(version, commit string) int {
	return NewApp(version, commit).Run(context.Background(), os.Args[1:])
}

func (a *App) Run(ctx context.Context, rawArgs []string) int {
	rest, err := a.extractGlobalFlags(rawArgs)
	if err != nil {
		return a.handleError(err)
	}
	if len(rest) == 0 {
		a.printRootHelp()
		return client.ExitOK
	}
	cmd, subArgs := rest[0], rest[1:]
	if cmd == "-v" || cmd == "--version" || cmd == "version" {
		return a.finish(a.emit(map[string]any{"version": a.Version, "commit": a.Commit}, "fenfa %s (%s)\n", a.Version, a.Commit))
	}
	if cmd == "help" {
		if len(subArgs) == 0 {
			a.printRootHelp()
			return client.ExitOK
		}
		a.Global.Help = true
		return a.Run(ctx, append(subArgs, "--help"))
	}
	cmds := map[string]func(context.Context, []string) error{
		"doctor": a.runDoctor, "schema": func(_ context.Context, s []string) error { return a.runSchema(s) },
		"auth": a.runAuth, "product": a.runProduct, "products": a.runProduct,
		"variant": a.runVariant, "variants": a.runVariant, "release": a.runRelease, "releases": a.runRelease,
		"device": a.runDevice, "devices": a.runDevice, "event": a.runEvent, "events": a.runEvent,
		"settings": a.runSettings, "token": a.runToken, "tokens": a.runToken,
		"skill": func(_ context.Context, s []string) error { return a.runSkill(s) },
	}
	if fn, ok := cmds[cmd]; ok {
		return a.finish(fn(ctx, subArgs))
	}
	if a.Global.Help {
		a.printRootHelp()
		return client.ExitOK
	}
	return a.handleError(&UsageError{Code: "UNKNOWN_COMMAND", Message: fmt.Sprintf("unknown command %q (run `fenfa --help` for usage)", cmd)})
}

func (a *App) finish(err error) int {
	if err != nil {
		return a.handleError(err)
	}
	return client.ExitOK
}

func (a *App) dispatch(args []string, group, usage string, subs map[string]func([]string) error) error {
	if len(args) == 0 {
		fmt.Fprintln(a.Stdout, "Usage: "+usage)
		return nil
	}
	if fn, ok := subs[args[0]]; ok {
		return fn(args[1:])
	}
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: "+usage)
		return nil
	}
	return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown %s subcommand %q", group, args[0])}
}

func (a *App) emit(jsonData any, format string, args ...any) error {
	if a.Global.JSON {
		a.writeJSON(jsonData)
		return nil
	}
	fmt.Fprintf(a.Stdout, format, args...)
	return nil
}

func (a *App) emitTable(jsonData any, emptyMsg, header string, rows [][]any, rowFmt string) error {
	if a.Global.JSON {
		a.writeJSON(jsonData)
		return nil
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, emptyMsg)
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, header)
	for _, r := range rows {
		fmt.Fprintf(tw, rowFmt+"\n", r...)
	}
	_ = tw.Flush()
	return nil
}

var subcmdValueFlags = map[string]bool{
	"--name": true, "--slug": true, "--description": true, "--q": true, "--published": true,
	"--limit": true, "--offset": true, "--platform": true, "--arch": true, "--installer-type": true,
	"--identifier": true, "--min-os": true, "--sort-order": true, "--variant": true, "--product": true,
	"--product-name": true, "--version": true, "--build": true, "--channel": true, "--changelog": true,
	"--changelog-file": true, "--artifact": true, "--dir": true, "--manifest": true, "--from": true,
	"--to": true, "--out": true, "--type": true, "--release": true, "--kind": true, "--file": true,
	"--target": true, "--primary-domain": true, "--secondary-domains": true, "--organization": true,
	"--storage-type": true, "--upload-domain": true, "--s3-endpoint": true, "--s3-bucket": true,
	"--s3-access-key": true, "--s3-secret-key": true, "--s3-public-url": true,
	"--products": true, "--apple-key-id": true, "--apple-issuer-id": true, "--apple-team-id": true, "--apple-private-key-file": true,
}

func (a *App) extractGlobalFlags(args []string) ([]string, error) {
	strFlags := map[string]*string{
		"--server": &a.Global.Server, "--url": &a.Global.Server, "--token": &a.Global.Token,
		"--upload-server": &a.Global.UploadServer, "--profile": &a.Global.Profile, "--config": &a.Global.ConfigPath,
	}
	boolFlags := map[string]*bool{
		"--json": &a.Global.JSON, "-j": &a.Global.JSON,
		"--quiet": &a.Global.Quiet, "-q": &a.Global.Quiet,
		"--help": &a.Global.Help, "-h": &a.Global.Help,
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(out, args[i:]...), nil
		}
		if subcmdValueFlags[arg] && i+1 < len(args) {
			out = append(out, arg, args[i+1])
			i++
			continue
		}
		if b, ok := boolFlags[arg]; ok {
			*b = true
			continue
		}
		if dst, ok := strFlags[arg]; ok {
			if i+1 >= len(args) {
				return nil, &UsageError{Code: "MISSING_FLAG_VALUE", Message: arg + " requires a value"}
			}
			i++
			*dst = args[i]
			continue
		}
		if name, val, hasEq := strings.Cut(arg, "="); hasEq {
			if dst, ok := strFlags[name]; ok {
				*dst = val
				continue
			}
		}
		out = append(out, arg)
	}
	return out, nil
}

func parseFlagsInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	boolFlags := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			boolFlags[f.Name] = true
		}
	})
	flagArgs, posArgs := make([]string, 0, len(args)), make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			posArgs = append(posArgs, arg)
			continue
		}
		flagArgs = append(flagArgs, arg)
		if !strings.Contains(arg, "=") && !boolFlags[strings.TrimLeft(arg, "-")] && i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return nil, &UsageError{Code: "INVALID_FLAGS", Message: err.Error()}
	}
	return append(posArgs, fs.Args()...), nil
}

func (a *App) resolveConfig() (*client.ResolvedConfig, error) {
	return client.Resolve(client.ResolveOptions{
		ConfigPath: a.Global.ConfigPath, Profile: a.Global.Profile,
		Server: a.Global.Server, Token: a.Global.Token, UploadServer: a.Global.UploadServer,
	})
}

func (a *App) newClient(requireToken bool) (*client.Client, *client.ResolvedConfig, error) {
	res, err := a.resolveConfig()
	if err != nil {
		return nil, nil, err
	}
	if res.Server == "" {
		return nil, res, &client.APIError{StatusCode: 401, Code: "NO_SERVER", Message: "server URL is not configured; run `fenfa auth login` or set FENFA_SERVER"}
	}
	if requireToken && !res.TokenSet {
		return nil, res, &client.APIError{StatusCode: 401, Code: "NO_TOKEN", Message: "auth token is not configured; run `fenfa auth login` or set FENFA_TOKEN"}
	}
	c := client.New(res.Server, res.Token)
	c.UploadURL, c.UserAgent = res.UploadServer, "fenfa-cli/"+a.Version
	return c, res, nil
}

func writeIndentedJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func (a *App) writeJSON(data any) { a.writeJSONResult(true, data) }
func (a *App) writeJSONResult(ok bool, data any) {
	writeIndentedJSON(a.Stdout, map[string]any{"ok": ok, "data": data})
}

func (a *App) handleError(err error) int {
	code, exitCode, msg := "ERROR", client.ExitGeneral, err.Error()
	var apiErr *client.APIError
	var usageErr *UsageError
	var partialErr *PartialError
	switch {
	case errors.As(err, &partialErr):
		code, exitCode, msg = firstNonEmpty(partialErr.Code, "PARTIAL_FAILURE"), client.ExitPartial, partialErr.Message
	case errors.As(err, &usageErr):
		code, exitCode, msg = firstNonEmpty(usageErr.Code, "INVALID_USAGE"), client.ExitUsage, usageErr.Message
	case errors.As(err, &apiErr):
		code, exitCode, msg = apiErr.Code, apiErr.ExitCode(), apiErr.Message
	}
	if a.Global.JSON {
		writeIndentedJSON(a.Stderr, map[string]any{"ok": false, "error": map[string]any{"code": code, "message": msg, "exit_code": exitCode}})
	} else {
		fmt.Fprintf(a.Stderr, "Error [%s]: %s\n", code, msg)
	}
	return exitCode
}

func (a *App) newTabWriter() *tabwriter.Writer { return tabwriter.NewWriter(a.Stdout, 0, 2, 2, ' ', 0) }

func (a *App) printRootHelp() {
	fmt.Fprint(a.Stdout, `fenfa - Agent-first multi-platform app distribution CLI
Usage: fenfa <command> [subcommand] [flags]

Commands: auth, doctor, product, variant, release, device, event, settings, token, skill, schema, version
Global Flags: --json/-j, --server/--url, --token, --upload-server, --profile, --config, --quiet/-q, --help/-h
Exit Codes: 0 OK, 1 general, 2 usage, 3 auth, 4 not found, 5 server/network, 6 partial
`)
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string     { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error { *s = append(*s, v); return nil }

type optionalBoolFlag struct{ set, value bool }

func (b *optionalBoolFlag) IsBoolFlag() bool { return true }
func (b *optionalBoolFlag) String() string {
	if !b.set {
		return ""
	}
	return strconv.FormatBool(b.value)
}
func (b *optionalBoolFlag) Set(v string) error {
	b.set = true
	switch strings.ToLower(v) {
	case "", "true", "1":
		b.value = true
	case "false", "0":
		b.value = false
	default:
		return fmt.Errorf("invalid boolean value %q", v)
	}
	return nil
}

type optionalStringFlag struct {
	set   bool
	value string
}

func (s *optionalStringFlag) String() string     { return s.value }
func (s *optionalStringFlag) Set(v string) error { s.set, s.value = true, v; return nil }

type optionalIntFlag struct {
	set   bool
	value int
}

func (o *optionalIntFlag) String() string { return strconv.Itoa(o.value) }
func (o *optionalIntFlag) Set(v string) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("invalid integer value %q", v)
	}
	o.set, o.value = true, n
	return nil
}

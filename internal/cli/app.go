package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/openprx/fenfa/internal/client"
)

// GlobalOptions hold CLI-wide flags that can appear anywhere on the command line.
type GlobalOptions struct {
	JSON         bool
	Quiet        bool
	Help         bool
	Server       string
	Token        string
	UploadServer string
	Profile      string
	ConfigPath   string
}

// App is the top-level CLI runner (injectable I/O for testing).
type App struct {
	Version string
	Commit  string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Global  GlobalOptions
}

// UsageError represents invalid user/agent arguments (exit code 2).
type UsageError struct {
	Code    string
	Message string
}

func (e *UsageError) Error() string { return e.Message }

// PartialError indicates a batch operation succeeded partially (exit code 6).
type PartialError struct {
	Code    string
	Message string
}

func (e *PartialError) Error() string { return e.Message }

// NewApp returns an App wired to standard OS streams.
func NewApp(version, commit string) *App {
	return &App{
		Version: version,
		Commit:  commit,
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}
}

// Execute runs the client CLI entry point and returns the process exit code.
func Execute(version, commit string) int {
	return NewApp(version, commit).Run(context.Background(), os.Args[1:])
}

// Run parses global flags, dispatches the subcommand, and returns an exit code.
func (a *App) Run(ctx context.Context, rawArgs []string) int {
	rest, err := a.extractGlobalFlags(rawArgs)
	if err != nil {
		return a.handleError(err)
	}

	if len(rest) == 0 {
		a.printRootHelp()
		return client.ExitOK
	}

	cmd := rest[0]
	subArgs := rest[1:]

	if cmd == "-v" || cmd == "--version" || cmd == "version" {
		return a.runVersion()
	}
	if cmd == "help" {
		if len(subArgs) == 0 {
			a.printRootHelp()
			return client.ExitOK
		}
		a.Global.Help = true
		return a.Run(ctx, append(subArgs, "--help"))
	}

	var runErr error
	switch cmd {
	case "doctor":
		runErr = a.runDoctor(ctx, subArgs)
	case "schema":
		runErr = a.runSchema(subArgs)
	case "auth":
		runErr = a.runAuth(ctx, subArgs)
	case "product", "products":
		runErr = a.runProduct(ctx, subArgs)
	case "variant", "variants":
		runErr = a.runVariant(ctx, subArgs)
	case "release", "releases":
		runErr = a.runRelease(ctx, subArgs)
	case "device", "devices":
		runErr = a.runDevice(ctx, subArgs)
	case "event", "events":
		runErr = a.runEvent(ctx, subArgs)
	case "settings":
		runErr = a.runSettings(ctx, subArgs)
	case "skill":
		runErr = a.runSkill(subArgs)
	default:
		if a.Global.Help {
			a.printRootHelp()
			return client.ExitOK
		}
		runErr = &UsageError{
			Code:    "UNKNOWN_COMMAND",
			Message: fmt.Sprintf("unknown command %q (run `fenfa --help` for usage)", cmd),
		}
	}

	if runErr != nil {
		return a.handleError(runErr)
	}
	return client.ExitOK
}

func (a *App) runVersion() int {
	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"version": a.Version,
			"commit":  a.Commit,
		})
		return client.ExitOK
	}
	fmt.Fprintf(a.Stdout, "fenfa %s (%s)\n", a.Version, a.Commit)
	return client.ExitOK
}

// extractGlobalFlags pulls global flags from anywhere before `--` so Agents can
// place `--json`, `--server`, `--token`, `--profile`, `--help` either before or
// after subcommands.
func (a *App) extractGlobalFlags(args []string) ([]string, error) {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			out = append(out, args[i:]...)
			break
		}
		switch {
		case arg == "--json" || arg == "-j":
			a.Global.JSON = true
		case arg == "--quiet" || arg == "-q":
			a.Global.Quiet = true
		case arg == "--help" || arg == "-h":
			a.Global.Help = true
		case arg == "--server" || arg == "--url":
			if i+1 >= len(args) {
				return nil, &UsageError{Code: "MISSING_FLAG_VALUE", Message: arg + " requires a value"}
			}
			i++
			a.Global.Server = args[i]
		case strings.HasPrefix(arg, "--server="):
			a.Global.Server = strings.TrimPrefix(arg, "--server=")
		case strings.HasPrefix(arg, "--url="):
			a.Global.Server = strings.TrimPrefix(arg, "--url=")
		case arg == "--token":
			if i+1 >= len(args) {
				return nil, &UsageError{Code: "MISSING_FLAG_VALUE", Message: "--token requires a value"}
			}
			i++
			a.Global.Token = args[i]
		case strings.HasPrefix(arg, "--token="):
			a.Global.Token = strings.TrimPrefix(arg, "--token=")
		case arg == "--upload-server":
			if i+1 >= len(args) {
				return nil, &UsageError{Code: "MISSING_FLAG_VALUE", Message: "--upload-server requires a value"}
			}
			i++
			a.Global.UploadServer = args[i]
		case strings.HasPrefix(arg, "--upload-server="):
			a.Global.UploadServer = strings.TrimPrefix(arg, "--upload-server=")
		case arg == "--profile":
			if i+1 >= len(args) {
				return nil, &UsageError{Code: "MISSING_FLAG_VALUE", Message: "--profile requires a value"}
			}
			i++
			a.Global.Profile = args[i]
		case strings.HasPrefix(arg, "--profile="):
			a.Global.Profile = strings.TrimPrefix(arg, "--profile=")
		case arg == "--config":
			if i+1 >= len(args) {
				return nil, &UsageError{Code: "MISSING_FLAG_VALUE", Message: "--config requires a value"}
			}
			i++
			a.Global.ConfigPath = args[i]
		case strings.HasPrefix(arg, "--config="):
			a.Global.ConfigPath = strings.TrimPrefix(arg, "--config=")
		default:
			out = append(out, arg)
		}
	}
	return out, nil
}

// parseFlagsInterspersed parses flags even when positional arguments appear
// before flags (e.g. `fenfa product update my-app --published=true`).
func parseFlagsInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)

	boolFlags := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			boolFlags[f.Name] = true
		}
	})

	flagArgs := make([]string, 0, len(args))
	posArgs := make([]string, 0, len(args))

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
		if strings.Contains(arg, "=") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if boolFlags[name] {
			continue
		}
		if i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}

	if err := fs.Parse(flagArgs); err != nil {
		return nil, &UsageError{Code: "INVALID_FLAGS", Message: err.Error()}
	}
	posArgs = append(posArgs, fs.Args()...)
	return posArgs, nil
}

func (a *App) resolveConfig() (*client.ResolvedConfig, error) {
	return client.Resolve(client.ResolveOptions{
		ConfigPath:   a.Global.ConfigPath,
		Profile:      a.Global.Profile,
		Server:       a.Global.Server,
		Token:        a.Global.Token,
		UploadServer: a.Global.UploadServer,
	})
}

func (a *App) newClient(requireToken bool) (*client.Client, *client.ResolvedConfig, error) {
	res, err := a.resolveConfig()
	if err != nil {
		return nil, nil, err
	}
	if res.Server == "" {
		return nil, res, &client.APIError{
			StatusCode: 401,
			Code:       "NO_SERVER",
			Message:    "server URL is not configured; run `fenfa auth login --server <url> --token <token>` or set FENFA_SERVER",
		}
	}
	if requireToken && !res.TokenSet {
		return nil, res, &client.APIError{
			StatusCode: 401,
			Code:       "NO_TOKEN",
			Message:    "auth token is not configured; run `fenfa auth login --server <url> --token <token>` or set FENFA_TOKEN",
		}
	}
	c := client.New(res.Server, res.Token)
	c.UploadURL = res.UploadServer
	c.UserAgent = "fenfa-cli/" + a.Version
	return c, res, nil
}

func (a *App) writeJSON(data any) {
	a.writeJSONResult(true, data)
}

func (a *App) writeJSONResult(ok bool, data any) {
	env := map[string]any{
		"ok":   ok,
		"data": data,
	}
	enc := json.NewEncoder(a.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(env)
}

func (a *App) handleError(err error) int {
	code := "ERROR"
	exitCode := client.ExitGeneral
	msg := err.Error()

	var apiErr *client.APIError
	var usageErr *UsageError
	var partialErr *PartialError
	switch {
	case errors.As(err, &partialErr):
		code = partialErr.Code
		if code == "" {
			code = "PARTIAL_FAILURE"
		}
		exitCode = client.ExitPartial
		msg = partialErr.Message
	case errors.As(err, &usageErr):
		code = usageErr.Code
		if code == "" {
			code = "INVALID_USAGE"
		}
		exitCode = client.ExitUsage
		msg = usageErr.Message
	case errors.As(err, &apiErr):
		code = apiErr.Code
		exitCode = apiErr.ExitCode()
		msg = apiErr.Message
	}

	if a.Global.JSON {
		env := map[string]any{
			"ok": false,
			"error": map[string]any{
				"code":      code,
				"message":   msg,
				"exit_code": exitCode,
			},
		}
		enc := json.NewEncoder(a.Stderr)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(env)
	} else {
		fmt.Fprintf(a.Stderr, "Error [%s]: %s\n", code, msg)
	}
	return exitCode
}

func (a *App) newTabWriter() *tabwriter.Writer {
	return tabwriter.NewWriter(a.Stdout, 0, 2, 2, ' ', 0)
}

func (a *App) printRootHelp() {
	var b bytes.Buffer
	fmt.Fprintf(&b, `fenfa - Agent-first multi-platform app distribution CLI

Usage:
  fenfa <command> [subcommand] [flags]

Core Commands:
  auth        Manage server profiles and tokens (login, status, profiles, use, logout)
  doctor      Verify configuration, server health, token scope, and integrations
  product     Manage products (list, get, create, update, publish, unpublish, delete)
  variant     Manage platform variants (list, create, ensure, update, stats, delete)
  release     Upload, parse, list, delete, and batch-publish multi-platform builds
  device      Manage iOS UDID devices & Apple Developer Portal registration
  event       Query and export distribution events and release logs
  settings    Read and update system settings (domains, S3/R2, Apple API)
  skill       Print or install the embedded Fenfa Agent Skill (SKILL.md)
  schema      Output machine-readable CLI command schema (JSON)
  version     Print version and commit info

Global Flags (accepted anywhere on the command line):
  --json, -j            Output deterministic JSON envelope {"ok": true, "data": ...}
  --server <url>        Override Fenfa server URL (env: FENFA_SERVER / FENFA_URL)
  --token <token>       Override auth token (env: FENFA_TOKEN)
  --upload-server <url> Override upload domain URL (env: FENFA_UPLOAD_URL)
  --profile <name>      Use named config profile (env: FENFA_PROFILE)
  --config <path>       Override CLI config file path (env: FENFA_CONFIG)
  --quiet, -q           Suppress non-essential progress output
  --help, -h            Show command help

Exit Codes:
  0  Success
  1  General error
  2  Invalid usage or arguments
  3  Authentication / permission error
  4  Resource not found
  5  Server or network error
  6  Partial failure in batch operation

Run "fenfa <command> --help" for details on any command.
`)
	_, _ = a.Stdout.Write(b.Bytes())
}

// stringSliceFlag allows passing a flag multiple times (e.g. --artifact ... --artifact ...).
type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// optionalBoolFlag tracks whether a boolean flag was explicitly supplied on the CLI.
type optionalBoolFlag struct {
	set   bool
	value bool
}

func (b *optionalBoolFlag) String() string {
	if !b.set {
		return ""
	}
	if b.value {
		return "true"
	}
	return "false"
}

func (b *optionalBoolFlag) IsBoolFlag() bool { return true }

func (b *optionalBoolFlag) Set(v string) error {
	b.set = true
	if v == "" || strings.EqualFold(v, "true") || v == "1" {
		b.value = true
		return nil
	}
	if strings.EqualFold(v, "false") || v == "0" {
		b.value = false
		return nil
	}
	return fmt.Errorf("invalid boolean value %q", v)
}

// optionalStringFlag tracks whether a string flag was explicitly supplied.
type optionalStringFlag struct {
	set   bool
	value string
}

func (s *optionalStringFlag) String() string { return s.value }
func (s *optionalStringFlag) Set(v string) error {
	s.set = true
	s.value = v
	return nil
}

// optionalIntFlag tracks whether an int flag was explicitly supplied.
type optionalIntFlag struct {
	set   bool
	value int
}

func (o *optionalIntFlag) String() string { return fmt.Sprintf("%d", o.value) }
func (o *optionalIntFlag) Set(v string) error {
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
		return fmt.Errorf("invalid integer value %q", v)
	}
	o.set = true
	o.value = n
	return nil
}

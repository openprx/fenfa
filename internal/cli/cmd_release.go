package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/openprx/fenfa/internal/client"
)

func (a *App) runRelease(ctx context.Context, args []string) error {
	if len(args) == 0 {
		a.printReleaseHelp()
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return a.runReleaseList(ctx, rest)
	case "parse":
		return a.runReleaseParse(ctx, rest)
	case "upload":
		return a.runReleaseUpload(ctx, rest)
	case "publish", "deploy":
		return a.runReleasePublish(ctx, rest)
	case "delete", "rm":
		return a.runReleaseDelete(ctx, rest)
	default:
		if a.Global.Help {
			a.printReleaseHelp()
			return nil
		}
		return &UsageError{Code: "UNKNOWN_SUBCOMMAND", Message: fmt.Sprintf("unknown release subcommand %q", sub)}
	}
}

func (a *App) printReleaseHelp() {
	fmt.Fprint(a.Stdout, `Usage: fenfa release <subcommand> [flags]

Manage and publish multi-platform application releases.

Subcommands:
  list      List releases for a product (--platform, --variant)
  parse     Inspect an installer file's metadata (server parser for IPA/APK + local inference)
  upload    Upload a single build artifact to a variant (or auto-match via --product)
  publish   Batch multi-platform release workflow (auto-detect, create missing product/variants, upload all, optionally publish)
  delete    Delete a release (--yes required)
`)
}

func (a *App) runReleaseList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa release list <product-id-or-slug> [flags]

Flags:
  --platform <p>       Filter by platform (ios, android, macos, windows, linux)
  --variant <id>       Filter by variant ID
`)
		return nil
	}
	fs := flag.NewFlagSet("release list", flag.ContinueOnError)
	platformFilter := fs.String("platform", "", "platform filter")
	variantFilter := fs.String("variant", "", "variant filter")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release list <product-id-or-slug>"}
	}
	normPlatform := ""
	if *platformFilter != "" {
		normPlatform = NormalizePlatform(*platformFilter)
		if normPlatform == "" {
			return &UsageError{Code: "INVALID_PLATFORM", Message: "unsupported platform " + *platformFilter}
		}
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	detail, err := c.GetProduct(ctx, pos[0])
	if err != nil {
		return err
	}

	type releaseRow struct {
		ReleaseID     string                      `json:"id"`
		VariantID     string                      `json:"variant_id"`
		Platform      string                      `json:"platform"`
		Arch          string                      `json:"arch,omitempty"`
		InstallerType string                      `json:"installer_type,omitempty"`
		Version       string                      `json:"version"`
		Build         int64                       `json:"build"`
		Channel       string                      `json:"channel,omitempty"`
		MinOS         string                      `json:"min_os,omitempty"`
		SizeBytes     int64                       `json:"size_bytes,omitempty"`
		DownloadCount int64                       `json:"download_count"`
		FileName      string                      `json:"file_name,omitempty"`
		CreatedAt     string                      `json:"created_at"`
		Profile       *client.ProvisioningProfile `json:"provisioning_profile,omitempty"`
	}

	rows := make([]releaseRow, 0)
	for _, v := range detail.Variants {
		if normPlatform != "" && NormalizePlatform(v.Platform) != normPlatform {
			continue
		}
		if *variantFilter != "" && v.ID != *variantFilter {
			continue
		}
		for _, r := range v.Releases {
			rows = append(rows, releaseRow{
				ReleaseID:     r.ID,
				VariantID:     v.ID,
				Platform:      v.Platform,
				Arch:          v.Arch,
				InstallerType: v.InstallerType,
				Version:       r.Version,
				Build:         r.Build,
				Channel:       r.Channel,
				MinOS:         r.MinOS,
				SizeBytes:     r.SizeBytes,
				DownloadCount: r.DownloadCount,
				FileName:      r.FileName,
				CreatedAt:     r.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
				Profile:       r.ProvisioningProfile,
			})
		}
	}

	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"product": detail.Product,
			"items":   rows,
			"total":   len(rows),
		})
		return nil
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, "No releases found.")
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintln(tw, "RELEASE ID\tPLATFORM\tARCH\tVERSION\tBUILD\tDOWNLOADS\tFILE")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\n",
			r.ReleaseID, r.Platform, valueOrDash(r.Arch), valueOrDash(r.Version), r.Build, r.DownloadCount, valueOrDash(r.FileName))
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runReleaseParse(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa release parse <file> [--local]

Inspect an installer file. By default, calls the server's /admin/api/parse-app
for .ipa/.apk packages to extract bundle ID, version, build, and provisioning profile,
and combines with local platform/arch/installer inference.

Flags:
  --local    Only perform local filename/extension detection without calling the server
`)
		return nil
	}
	fs := flag.NewFlagSet("release parse", flag.ContinueOnError)
	localOnly := fs.Bool("local", false, "local filename detection only")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release parse <file> [--local]"}
	}
	filePath := pos[0]
	st, err := os.Stat(filePath)
	if err != nil {
		return &UsageError{Code: "FILE_NOT_FOUND", Message: err.Error()}
	}
	detected := DetectArtifact(filePath)
	out := map[string]any{
		"file":       filePath,
		"size_bytes": st.Size(),
		"detected":   detected,
	}

	ext := DetectFileExt(filePath)
	if !*localOnly && (ext == ".ipa" || ext == ".apk") {
		c, _, err := a.newClient(true)
		if err != nil {
			return err
		}
		parsed, err := c.ParseApp(ctx, filePath)
		if err != nil {
			return err
		}
		// Strip large base64 icon from CLI output to keep Agent context clean.
		if _, hasIcon := parsed["icon_base64"]; hasIcon {
			parsed["has_icon"] = true
			delete(parsed, "icon_base64")
		}
		out["parsed"] = parsed
	}

	if a.Global.JSON {
		a.writeJSON(out)
		return nil
	}
	tw := a.newTabWriter()
	fmt.Fprintf(tw, "File:\t%s (%d bytes)\n", detected.FileName, st.Size())
	fmt.Fprintf(tw, "Platform:\t%s\n", valueOrDash(detected.Platform))
	fmt.Fprintf(tw, "Arch:\t%s\n", valueOrDash(detected.Arch))
	fmt.Fprintf(tw, "Installer:\t%s\n", valueOrDash(detected.InstallerType))
	fmt.Fprintf(tw, "Version Hint:\t%s\n", valueOrDash(detected.Version))
	if parsed, ok := out["parsed"].(map[string]any); ok {
		for _, key := range []string{"app_name", "bundle_id", "package_name", "version", "version_name", "build", "version_code", "min_os", "min_sdk"} {
			if v, exists := parsed[key]; exists && fmt.Sprint(v) != "" {
				fmt.Fprintf(tw, "Parsed %s:\t%v\n", key, v)
			}
		}
	}
	_ = tw.Flush()
	return nil
}

func (a *App) runReleaseUpload(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa release upload <file> [flags]

Upload a single build artifact. Specify either --variant <variant-id> directly
OR --product <id|slug> to automatically match (or create with --create-missing) the variant.

Flags:
  --variant <id>            Target variant ID
  --product <id|slug>       Target product ID or slug (alternative to --variant)
  --platform <p>            Override detected platform (ios|android|macos|windows|linux)
  --arch <arch>             Override detected architecture (arm64|x86_64|universal|x86)
  --installer-type <t>      Override detected installer type
  --create-missing          Auto-create missing product/variant when using --product
  --version <ver>           Release version string
  --build <num>             Integer build number
  --channel <name>          Release channel (e.g. beta, internal, stable)
  --min-os <ver>            Minimum OS version
  --changelog <text>        Release notes text
  --changelog-file <path>   Read release notes from a file
  --no-smart                Use /upload instead of /smart-upload
  --dry-run                 Preview planned variant match/upload without mutating server
`)
		return nil
	}

	fs := flag.NewFlagSet("release upload", flag.ContinueOnError)
	variantID := fs.String("variant", "", "variant ID")
	productRef := fs.String("product", "", "product ID or slug")
	platform := fs.String("platform", "", "platform override")
	arch := fs.String("arch", "", "arch override")
	installerType := fs.String("installer-type", "", "installer type override")
	createMissing := fs.Bool("create-missing", false, "auto-create missing product/variant")
	version := fs.String("version", "", "version string")
	build := fs.Int64("build", 0, "build number")
	channel := fs.String("channel", "", "channel")
	minOS := fs.String("min-os", "", "minimum OS")
	changelog := fs.String("changelog", "", "changelog text")
	changelogFile := fs.String("changelog-file", "", "changelog file path")
	noSmart := fs.Bool("no-smart", false, "disable smart-upload")
	dryRun := fs.Bool("dry-run", false, "preview without uploading")

	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release upload <file> (--variant <id> | --product <id|slug>) [flags]"}
	}
	filePath := pos[0]
	if _, err := os.Stat(filePath); err != nil {
		return &UsageError{Code: "FILE_NOT_FOUND", Message: err.Error()}
	}
	notes, err := loadChangelog(*changelog, *changelogFile)
	if err != nil {
		return err
	}

	spec := DetectArtifact(filePath)
	if *platform != "" {
		spec.Platform = NormalizePlatform(*platform)
		if spec.Platform == "" {
			return &UsageError{Code: "INVALID_PLATFORM", Message: "unsupported platform " + *platform}
		}
	}
	if *arch != "" {
		spec.Arch = NormalizeArch(*arch)
	}
	if *installerType != "" {
		spec.InstallerType = strings.ToLower(strings.TrimSpace(*installerType))
	}
	if *version != "" {
		spec.Version = *version
	}
	spec.Build = *build
	spec.Channel = *channel
	spec.MinOS = *minOS
	spec.Changelog = notes

	targetVariantID := strings.TrimSpace(*variantID)
	if targetVariantID == "" && strings.TrimSpace(*productRef) == "" {
		return &UsageError{Code: "MISSING_TARGET", Message: "specify either --variant <variant-id> or --product <id|slug>"}
	}

	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}

	variantCreated := false
	productCreated := false
	if targetVariantID == "" {
		if spec.Platform == "" {
			return &UsageError{
				Code:    "AMBIGUOUS_PLATFORM",
				Message: fmt.Sprintf("cannot infer platform for %q; pass --platform <ios|android|macos|windows|linux>", spec.FileName),
			}
		}
		detail, err := c.GetProduct(ctx, *productRef)
		if err != nil {
			var apiErr *client.APIError
			if isAPIStatus(err, 404, &apiErr) && *createMissing {
				if *dryRun {
					a.outputUploadDryRun(spec, *productRef, "create", "create")
					return nil
				}
				pub := false
				prod, cErr := c.CreateProduct(ctx, client.ProductCreateInput{
					Name:      *productRef,
					Slug:      *productRef,
					Published: &pub,
				})
				if cErr != nil {
					return cErr
				}
				productCreated = true
				detail = &client.ProductDetail{Product: *prod}
			} else {
				return err
			}
		}

		matched := MatchVariant(detail.Variants, spec)
		if matched != nil {
			targetVariantID = matched.ID
		} else if *createMissing {
			if *dryRun {
				a.outputUploadDryRun(spec, detail.Product.Slug, "existing", "create")
				return nil
			}
			pub := true
			v, cErr := c.CreateVariant(ctx, detail.Product.ID, client.VariantInput{
				Platform:      spec.Platform,
				Arch:          spec.Arch,
				InstallerType: spec.InstallerType,
				DisplayName:   DefaultVariantDisplayName(detail.Product.Name, spec),
				MinOS:         spec.MinOS,
				Published:     &pub,
			})
			if cErr != nil {
				return cErr
			}
			targetVariantID = v.ID
			variantCreated = true
		} else {
			return &client.APIError{
				StatusCode: 404,
				Code:       "VARIANT_NOT_FOUND",
				Message:    fmt.Sprintf("no matching variant for %s/%s (%s) under product %q; pass --create-missing or --variant", spec.Platform, valueOrDash(spec.Arch), valueOrDash(spec.InstallerType), detail.Product.Slug),
			}
		}
	}

	if *dryRun {
		a.outputUploadDryRun(spec, *productRef, "existing", targetVariantID)
		return nil
	}

	useSmart := !*noSmart && (spec.Platform == "ios" || spec.Platform == "android" || DetectFileExt(filePath) == ".ipa" || DetectFileExt(filePath) == ".apk")
	res, err := c.Upload(ctx, client.UploadRequest{
		VariantID:  targetVariantID,
		FilePath:   filePath,
		Version:    spec.Version,
		Build:      spec.Build,
		Channel:    spec.Channel,
		MinOS:      spec.MinOS,
		Changelog:  spec.Changelog,
		Smart:      useSmart,
		OnProgress: a.progressPrinter(spec.FileName),
	})
	if err != nil {
		return err
	}
	a.finishProgress()

	if a.Global.JSON {
		a.writeJSON(map[string]any{
			"product_created": productCreated,
			"variant_created": variantCreated,
			"smart_upload":    useSmart,
			"app":             res.App,
			"release":         res.Release,
			"urls":            res.URLs,
		})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Uploaded %s -> release %s (%s build %d)\n", spec.FileName, res.Release.ID, valueOrDash(res.Release.Version), res.Release.Build)
	fmt.Fprintf(a.Stdout, "Page URL:     %s\n", res.URLs.Page)
	fmt.Fprintf(a.Stdout, "Release URL:  %s\n", res.URLs.ReleasePage)
	fmt.Fprintf(a.Stdout, "Download URL: %s\n", res.URLs.Download)
	if res.URLs.IOSInstall != "" && res.App.Platform == "ios" {
		fmt.Fprintf(a.Stdout, "iOS Install:  %s\n", res.URLs.IOSInstall)
	}
	return nil
}

func (a *App) outputUploadDryRun(spec ArtifactSpec, productRef, productAction, variantAction string) {
	plan := map[string]any{
		"dry_run":        true,
		"product":        productRef,
		"product_action": productAction,
		"variant_action": variantAction,
		"artifact":       spec,
	}
	if a.Global.JSON {
		a.writeJSON(plan)
		return
	}
	fmt.Fprintf(a.Stdout, "[dry-run] Would upload %s (%s/%s %s) -> product=%s (%s), variant=%s\n",
		spec.FileName, spec.Platform, valueOrDash(spec.Arch), valueOrDash(spec.InstallerType), valueOrDash(productRef), productAction, variantAction)
}

// ReleaseManifest is the optional declarative JSON format accepted by `fenfa release publish --manifest`.
type ReleaseManifest struct {
	Product       string               `json:"product"`
	ProductName   string               `json:"product_name,omitempty"`
	Description   string               `json:"description,omitempty"`
	Version       string               `json:"version,omitempty"`
	Build         int64                `json:"build,omitempty"`
	Channel       string               `json:"channel,omitempty"`
	MinOS         string               `json:"min_os,omitempty"`
	Changelog     string               `json:"changelog,omitempty"`
	ChangelogFile string               `json:"changelog_file,omitempty"`
	CreateMissing bool                 `json:"create_missing,omitempty"`
	Public        bool                 `json:"public,omitempty"`
	Artifacts     []ManifestArtifact   `json:"artifacts"`
}

type ManifestArtifact struct {
	File          string `json:"file"`
	Platform      string `json:"platform,omitempty"`
	Arch          string `json:"arch,omitempty"`
	InstallerType string `json:"installer_type,omitempty"`
	VariantID     string `json:"variant_id,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	Identifier    string `json:"identifier,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
	Version       string `json:"version,omitempty"`
	Build         int64  `json:"build,omitempty"`
	Channel       string `json:"channel,omitempty"`
	Changelog     string `json:"changelog,omitempty"`
}

func (a *App) runReleasePublish(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, `Usage: fenfa release publish [flags] [files...]

Agent-first multi-platform batch publish workflow:
  1. Auto-detects platform, architecture, and installer type for each artifact
     (or reads explicit specs via --artifact / --manifest / --dir)
  2. Resolves the target product and matches existing variants (or creates missing ones with --create-missing)
  3. Uploads all artifacts in one command (smart-upload for IPA/APK, standard upload for desktop)
  4. Optionally publishes the product publicly (--public)
  5. Returns a unified receipt with product page URL and per-platform download/install URLs

Flags:
  --product <id|slug>         Target product ID or slug (required unless in --manifest)
  --product-name <name>       Display name when creating a new product (defaults to --product)
  --description <text>        Product description when creating a new product
  --version <ver>             Shared version string for all artifacts
  --build <num>               Shared build number for all artifacts
  --channel <name>            Shared channel (e.g. stable, beta, internal)
  --min-os <ver>              Shared minimum OS version
  --changelog <text>          Shared release notes
  --changelog-file <path>     Read shared release notes from file
  --artifact <spec>           Repeatable explicit mapping: platform[:arch[:installer]]=path
  --dir <path>                Scan directory (non-recursive) for supported installer files
  --manifest <path.json>      Load release plan from a JSON manifest file
  --create-missing            Auto-create missing product and platform variants
  --public                    Set product published=true after all uploads succeed
  --no-smart                  Disable smart-upload for IPA/APK
  --dry-run                   Validate files and preview exact plan without making changes
`)
		return nil
	}

	fs := flag.NewFlagSet("release publish", flag.ContinueOnError)
	productRef := fs.String("product", "", "product ID or slug")
	productName := fs.String("product-name", "", "product display name")
	description := fs.String("description", "", "product description")
	version := fs.String("version", "", "version")
	build := fs.Int64("build", 0, "build number")
	channel := fs.String("channel", "", "channel")
	minOS := fs.String("min-os", "", "min OS")
	changelog := fs.String("changelog", "", "changelog")
	changelogFile := fs.String("changelog-file", "", "changelog file")
	dirPath := fs.String("dir", "", "directory of build artifacts")
	manifestPath := fs.String("manifest", "", "JSON release manifest file")
	createMissing := fs.Bool("create-missing", false, "auto-create missing product and variants")
	makePublic := fs.Bool("public", false, "publish product after all uploads succeed")
	noSmart := fs.Bool("no-smart", false, "disable smart-upload")
	dryRun := fs.Bool("dry-run", false, "dry run")
	var artifactFlags stringSliceFlag
	fs.Var(&artifactFlags, "artifact", "explicit artifact mapping")

	posFiles, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}

	var manifest *ReleaseManifest
	manifestBaseDir := ""
	if *manifestPath != "" {
		raw, err := os.ReadFile(*manifestPath)
		if err != nil {
			return &UsageError{Code: "MANIFEST_READ_ERROR", Message: err.Error()}
		}
		var m ReleaseManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return &UsageError{Code: "MANIFEST_PARSE_ERROR", Message: err.Error()}
		}
		manifest = &m
		manifestBaseDir = filepath.Dir(*manifestPath)
	}

	effectiveProduct := strings.TrimSpace(*productRef)
	effectiveName := strings.TrimSpace(*productName)
	effectiveDesc := *description
	effectiveVer := strings.TrimSpace(*version)
	effectiveBuild := *build
	effectiveChannel := strings.TrimSpace(*channel)
	effectiveMinOS := strings.TrimSpace(*minOS)
	effectiveCreateMissing := *createMissing
	effectivePublic := *makePublic
	effectiveChangelog := *changelog
	effectiveChangelogFile := *changelogFile

	if manifest != nil {
		if effectiveProduct == "" {
			effectiveProduct = strings.TrimSpace(manifest.Product)
		}
		if effectiveName == "" {
			effectiveName = strings.TrimSpace(manifest.ProductName)
		}
		if effectiveDesc == "" {
			effectiveDesc = manifest.Description
		}
		if effectiveVer == "" {
			effectiveVer = strings.TrimSpace(manifest.Version)
		}
		if effectiveBuild == 0 {
			effectiveBuild = manifest.Build
		}
		if effectiveChannel == "" {
			effectiveChannel = strings.TrimSpace(manifest.Channel)
		}
		if effectiveMinOS == "" {
			effectiveMinOS = strings.TrimSpace(manifest.MinOS)
		}
		if !effectiveCreateMissing && manifest.CreateMissing {
			effectiveCreateMissing = true
		}
		if !effectivePublic && manifest.Public {
			effectivePublic = true
		}
		if effectiveChangelog == "" && effectiveChangelogFile == "" {
			effectiveChangelog = manifest.Changelog
			if manifest.ChangelogFile != "" {
				if filepath.IsAbs(manifest.ChangelogFile) {
					effectiveChangelogFile = manifest.ChangelogFile
				} else {
					effectiveChangelogFile = filepath.Join(manifestBaseDir, manifest.ChangelogFile)
				}
			}
		}
	}

	if effectiveProduct == "" {
		return &UsageError{Code: "MISSING_PRODUCT", Message: "--product <id|slug> is required (or specify \"product\" in --manifest)"}
	}
	if effectiveName == "" {
		effectiveName = effectiveProduct
	}

	sharedNotes, err := loadChangelog(effectiveChangelog, effectiveChangelogFile)
	if err != nil {
		return err
	}

	// Collect artifacts from manifest, --dir, --artifact, and positional files
	specs := make([]ArtifactSpec, 0)
	if manifest != nil {
		for _, ma := range manifest.Artifacts {
			fp := ma.File
			if !filepath.IsAbs(fp) {
				fp = filepath.Join(manifestBaseDir, fp)
			}
			spec := DetectArtifact(fp)
			if ma.Platform != "" {
				spec.Platform = NormalizePlatform(ma.Platform)
				if spec.Platform == "" {
					return &UsageError{Code: "INVALID_PLATFORM", Message: fmt.Sprintf("unsupported platform %q in manifest for %s", ma.Platform, ma.File)}
				}
				spec.DetectedBy = "manifest"
			}
			if ma.Arch != "" {
				spec.Arch = NormalizeArch(ma.Arch)
			}
			if ma.InstallerType != "" {
				spec.InstallerType = strings.ToLower(strings.TrimSpace(ma.InstallerType))
			}
			spec.VariantID = strings.TrimSpace(ma.VariantID)
			spec.DisplayName = strings.TrimSpace(ma.DisplayName)
			spec.Identifier = strings.TrimSpace(ma.Identifier)
			spec.MinOS = firstNonEmpty(ma.MinOS, effectiveMinOS)
			spec.Version = firstNonEmpty(ma.Version, effectiveVer, spec.Version)
			if ma.Build > 0 {
				spec.Build = ma.Build
			} else {
				spec.Build = effectiveBuild
			}
			spec.Channel = firstNonEmpty(ma.Channel, effectiveChannel)
			spec.Changelog = firstNonEmpty(ma.Changelog, sharedNotes)
			specs = append(specs, spec)
		}
	}

	if *dirPath != "" {
		entries, err := os.ReadDir(*dirPath)
		if err != nil {
			return &UsageError{Code: "DIR_READ_ERROR", Message: err.Error()}
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if IsSupportedInstallerFile(e.Name()) {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			spec := DetectArtifact(filepath.Join(*dirPath, name))
			applySharedReleaseDefaults(&spec, effectiveVer, effectiveBuild, effectiveChannel, effectiveMinOS, sharedNotes)
			specs = append(specs, spec)
		}
	}

	for _, raw := range artifactFlags {
		spec, err := ParseArtifactFlag(raw)
		if err != nil {
			return err
		}
		applySharedReleaseDefaults(&spec, effectiveVer, effectiveBuild, effectiveChannel, effectiveMinOS, sharedNotes)
		specs = append(specs, spec)
	}

	for _, fp := range posFiles {
		spec := DetectArtifact(fp)
		applySharedReleaseDefaults(&spec, effectiveVer, effectiveBuild, effectiveChannel, effectiveMinOS, sharedNotes)
		specs = append(specs, spec)
	}

	if len(specs) == 0 {
		return &UsageError{Code: "NO_ARTIFACTS", Message: "no artifacts specified (pass file paths, --dir, --artifact, or --manifest)"}
	}

	// Pre-flight validate every file locally before mutating anything on the server
	for _, spec := range specs {
		st, err := os.Stat(spec.FilePath)
		if err != nil {
			return &UsageError{Code: "FILE_NOT_FOUND", Message: fmt.Sprintf("artifact %q: %v", spec.FilePath, err)}
		}
		if st.IsDir() {
			return &UsageError{Code: "IS_DIRECTORY", Message: fmt.Sprintf("artifact %q is a directory (use --dir to scan directories)", spec.FilePath)}
		}
		if spec.VariantID == "" && spec.Platform == "" {
			return &UsageError{
				Code:    "AMBIGUOUS_PLATFORM",
				Message: fmt.Sprintf("cannot infer platform for %q; pass --artifact <platform>[:<arch>[:<type>]]=%s", spec.FileName, spec.FilePath),
			}
		}
	}

	c, res, err := a.newClient(true)
	if err != nil {
		return err
	}

	// Check product state on server
	var detail *client.ProductDetail
	productExists := true
	detail, err = c.GetProduct(ctx, effectiveProduct)
	if err != nil {
		var apiErr *client.APIError
		if isAPIStatus(err, 404, &apiErr) {
			productExists = false
			if !effectiveCreateMissing {
				return &client.APIError{
					StatusCode: 404,
					Code:       "PRODUCT_NOT_FOUND",
					Message:    fmt.Sprintf("product %q not found; pass --create-missing to create it automatically", effectiveProduct),
				}
			}
		} else {
			return err
		}
	}

	// Build execution plan
	type plannedItem struct {
		Spec          ArtifactSpec `json:"artifact"`
		VariantAction string       `json:"variant_action"` // "existing" | "create"
		VariantID     string       `json:"variant_id,omitempty"`
		SmartUpload   bool         `json:"smart_upload"`
	}

	planItems := make([]plannedItem, 0, len(specs))
	var existingVariants []client.Variant
	if productExists && detail != nil {
		existingVariants = append(existingVariants, detail.Variants...)
	}

	for _, spec := range specs {
		useSmart := !*noSmart && (spec.Platform == "ios" || spec.Platform == "android" || DetectFileExt(spec.FilePath) == ".ipa" || DetectFileExt(spec.FilePath) == ".apk")
		if spec.VariantID != "" {
			planItems = append(planItems, plannedItem{
				Spec:          spec,
				VariantAction: "existing",
				VariantID:     spec.VariantID,
				SmartUpload:   useSmart,
			})
			continue
		}
		matched := MatchVariant(existingVariants, spec)
		if matched != nil {
			planItems = append(planItems, plannedItem{
				Spec:          spec,
				VariantAction: "existing",
				VariantID:     matched.ID,
				SmartUpload:   useSmart,
			})
		} else {
			if !effectiveCreateMissing {
				return &client.APIError{
					StatusCode: 404,
					Code:       "VARIANT_NOT_FOUND",
					Message:    fmt.Sprintf("no variant matching %s/%s (%s) under product %q; pass --create-missing to auto-create", spec.Platform, valueOrDash(spec.Arch), valueOrDash(spec.InstallerType), effectiveProduct),
				}
			}
			planItems = append(planItems, plannedItem{
				Spec:          spec,
				VariantAction: "create",
				SmartUpload:   useSmart,
			})
		}
	}

	productAction := "existing"
	if !productExists {
		productAction = "create"
	}

	if *dryRun {
		plan := map[string]any{
			"dry_run":              true,
			"product":              effectiveProduct,
			"product_action":       productAction,
			"will_publish_product": effectivePublic,
			"items":                planItems,
		}
		if a.Global.JSON {
			a.writeJSON(plan)
			return nil
		}
		fmt.Fprintf(a.Stdout, "[dry-run] Product: %s (%s), publish_after=%v\n", effectiveProduct, productAction, effectivePublic)
		tw := a.newTabWriter()
		fmt.Fprintln(tw, "FILE\tPLATFORM\tARCH\tTYPE\tVERSION\tVARIANT\tSMART")
		for _, item := range planItems {
			vLabel := item.VariantID
			if vLabel == "" {
				vLabel = "<create>"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%v\n",
				item.Spec.FileName, item.Spec.Platform, valueOrDash(item.Spec.Arch), valueOrDash(item.Spec.InstallerType), valueOrDash(item.Spec.Version), vLabel, item.SmartUpload)
		}
		_ = tw.Flush()
		return nil
	}

	// Execute: create product if missing
	productCreated := false
	var product client.ProductSummary
	if !productExists {
		pub := false
		in := client.ProductCreateInput{
			Name:      effectiveName,
			Slug:      effectiveProduct,
			Published: &pub,
		}
		if effectiveDesc != "" {
			in.Description = &effectiveDesc
		}
		created, err := c.CreateProduct(ctx, in)
		if err != nil {
			return err
		}
		product = *created
		productCreated = true
		existingVariants = nil
	} else {
		product = detail.Product
	}

	type publishItemResult struct {
		File           string `json:"file"`
		Platform       string `json:"platform"`
		Arch           string `json:"arch,omitempty"`
		InstallerType  string `json:"installer_type,omitempty"`
		VariantID      string `json:"variant_id,omitempty"`
		VariantCreated bool   `json:"variant_created"`
		Success        bool   `json:"success"`
		Error          string `json:"error,omitempty"`
		ReleaseID      string `json:"release_id,omitempty"`
		Version        string `json:"version,omitempty"`
		Build          int64  `json:"build,omitempty"`
		DownloadURL    string `json:"download_url,omitempty"`
		ReleaseURL     string `json:"release_url,omitempty"`
		IOSInstallURL  string `json:"ios_install_url,omitempty"`
	}

	results := make([]publishItemResult, 0, len(planItems))
	succeeded := 0
	failed := 0

	for _, item := range planItems {
		resItem := publishItemResult{
			File:          item.Spec.FileName,
			Platform:      item.Spec.Platform,
			Arch:          item.Spec.Arch,
			InstallerType: item.Spec.InstallerType,
		}

		targetVariantID := item.VariantID
		if targetVariantID == "" {
			// Re-check against variants created earlier in this same batch (e.g., two builds for the same platform)
			if matched := MatchVariant(existingVariants, item.Spec); matched != nil {
				targetVariantID = matched.ID
			} else {
				pub := true
				disp := item.Spec.DisplayName
				if disp == "" {
					disp = DefaultVariantDisplayName(product.Name, item.Spec)
				}
				v, vErr := c.CreateVariant(ctx, product.ID, client.VariantInput{
					Platform:      item.Spec.Platform,
					Arch:          item.Spec.Arch,
					InstallerType: item.Spec.InstallerType,
					Identifier:    item.Spec.Identifier,
					DisplayName:   disp,
					MinOS:         item.Spec.MinOS,
					Published:     &pub,
				})
				if vErr != nil {
					resItem.Success = false
					resItem.Error = "create variant: " + vErr.Error()
					failed++
					results = append(results, resItem)
					continue
				}
				targetVariantID = v.ID
				resItem.VariantCreated = true
				existingVariants = append(existingVariants, *v)
			}
		}
		resItem.VariantID = targetVariantID

		up, upErr := c.Upload(ctx, client.UploadRequest{
			VariantID:  targetVariantID,
			FilePath:   item.Spec.FilePath,
			Version:    item.Spec.Version,
			Build:      item.Spec.Build,
			Channel:    item.Spec.Channel,
			MinOS:      item.Spec.MinOS,
			Changelog:  item.Spec.Changelog,
			Smart:      item.SmartUpload,
			OnProgress: a.progressPrinter(item.Spec.FileName),
		})
		a.finishProgress()
		if upErr != nil {
			resItem.Success = false
			resItem.Error = upErr.Error()
			failed++
			results = append(results, resItem)
			continue
		}

		resItem.Success = true
		resItem.ReleaseID = up.Release.ID
		resItem.Version = up.Release.Version
		resItem.Build = up.Release.Build
		resItem.DownloadURL = up.URLs.Download
		resItem.ReleaseURL = up.URLs.ReleasePage
		if item.Spec.Platform == "ios" {
			resItem.IOSInstallURL = up.URLs.IOSInstall
		}
		succeeded++
		results = append(results, resItem)
	}

	var publishErr error
	if effectivePublic && failed == 0 && !product.Published {
		pub := true
		updated, err := c.UpdateProduct(ctx, product.ID, client.ProductUpdateInput{Published: &pub})
		if err != nil {
			publishErr = &PartialError{
				Code:    "PRODUCT_PUBLISH_FAILED",
				Message: fmt.Sprintf("all artifacts uploaded, but publication could not be confirmed: %v; retry only `fenfa product publish %s` using the same server and profile", err, product.ID),
			}
		} else {
			product = *updated
		}
	}

	pageURL := fmt.Sprintf("%s/products/%s", res.Server, product.Slug)
	summary := map[string]any{
		"product":           product,
		"product_created":   productCreated,
		"product_published": product.Published,
		"page_url":          pageURL,
		"total":             len(results),
		"succeeded":         succeeded,
		"failed":            failed,
		"results":           results,
	}

	if a.Global.JSON {
		a.writeJSONResult(failed == 0 && publishErr == nil, summary)
	} else {
		fmt.Fprintf(a.Stdout, "Product: %s (%s) — %s\n", product.Name, product.ID, pageURL)
		fmt.Fprintf(a.Stdout, "Published: %v | Uploaded: %d/%d\n\n", product.Published, succeeded, len(results))
		tw := a.newTabWriter()
		fmt.Fprintln(tw, "STATUS\tPLATFORM\tARCH\tRELEASE\tVERSION\tFILE\tDETAIL")
		for _, r := range results {
			status := "OK"
			detailStr := r.DownloadURL
			if !r.Success {
				status = "FAIL"
				detailStr = r.Error
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				status, r.Platform, valueOrDash(r.Arch), valueOrDash(r.ReleaseID), valueOrDash(r.Version), r.File, detailStr)
		}
		_ = tw.Flush()
	}

	if failed > 0 && succeeded > 0 {
		return &PartialError{Code: "PARTIAL_PUBLISH", Message: fmt.Sprintf("%d of %d artifacts failed to upload", failed, len(results))}
	}
	if failed > 0 {
		return &client.APIError{StatusCode: 500, Code: "PUBLISH_FAILED", Message: fmt.Sprintf("all %d artifacts failed to upload", failed)}
	}
	return publishErr
}

func (a *App) runReleaseDelete(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprint(a.Stdout, "Usage: fenfa release delete <release-id> --yes\n")
		return nil
	}
	fs := flag.NewFlagSet("release delete", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "confirm deletion")
	force := fs.Bool("force", false, "alias for --yes")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release delete <release-id> --yes"}
	}
	if !*yes && !*force {
		return &UsageError{Code: "CONFIRMATION_REQUIRED", Message: "destructive action requires --yes flag"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	if err := c.DeleteRelease(ctx, pos[0]); err != nil {
		return err
	}
	if a.Global.JSON {
		a.writeJSON(map[string]any{"deleted": pos[0]})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Deleted release %s\n", pos[0])
	return nil
}

func applySharedReleaseDefaults(spec *ArtifactSpec, version string, build int64, channel, minOS, changelog string) {
	if version != "" {
		spec.Version = version
	}
	if build > 0 {
		spec.Build = build
	}
	if channel != "" {
		spec.Channel = channel
	}
	if minOS != "" {
		spec.MinOS = minOS
	}
	if changelog != "" {
		spec.Changelog = changelog
	}
}

func loadChangelog(inline, filePath string) (string, error) {
	if filePath != "" {
		b, err := os.ReadFile(filePath)
		if err != nil {
			return "", &UsageError{Code: "CHANGELOG_READ_ERROR", Message: err.Error()}
		}
		return strings.TrimSpace(string(b)), nil
	}
	return inline, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (a *App) progressPrinter(label string) func(sent, total int64) {
	if a.Global.JSON || a.Global.Quiet {
		return nil
	}
	var lastPct int64 = -1
	return func(sent, total int64) {
		if total <= 0 {
			return
		}
		pct := sent * 100 / total
		if pct != lastPct && (pct == 100 || pct-lastPct >= 10) {
			lastPct = pct
			fmt.Fprintf(a.Stderr, "\rUploading %s: %d%% (%d/%d bytes)", label, pct, sent, total)
		}
	}
}

func (a *App) finishProgress() {
	if !a.Global.JSON && !a.Global.Quiet {
		fmt.Fprintln(a.Stderr)
	}
}

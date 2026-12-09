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
	"sync"

	"github.com/openprx/fenfa/internal/client"
)

type ReleaseManifest struct {
	Product       string             `json:"product"`
	ProductName   string             `json:"product_name,omitempty"`
	Description   string             `json:"description,omitempty"`
	Version       string             `json:"version,omitempty"`
	Build         int64              `json:"build,omitempty"`
	Channel       string             `json:"channel,omitempty"`
	MinOS         string             `json:"min_os,omitempty"`
	Changelog     string             `json:"changelog,omitempty"`
	ChangelogFile string             `json:"changelog_file,omitempty"`
	CreateMissing bool               `json:"create_missing,omitempty"`
	Public        bool               `json:"public,omitempty"`
	Artifacts     []ManifestArtifact `json:"artifacts"`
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

type releaseMetaFlags struct {
	product, version, channel, minOS, changelog, changelogFile string
	build                                                      int64
	createMissing, noSmart, dryRun                             bool
}

func bindReleaseMetaFlags(fs *flag.FlagSet, m *releaseMetaFlags) {
	fs.StringVar(&m.product, "product", "", "")
	fs.StringVar(&m.version, "version", "", "")
	fs.Int64Var(&m.build, "build", 0, "")
	fs.StringVar(&m.channel, "channel", "", "")
	fs.StringVar(&m.minOS, "min-os", "", "")
	fs.StringVar(&m.changelog, "changelog", "", "")
	fs.StringVar(&m.changelogFile, "changelog-file", "", "")
	fs.BoolVar(&m.createMissing, "create-missing", false, "")
	fs.BoolVar(&m.noSmart, "no-smart", false, "")
	fs.BoolVar(&m.dryRun, "dry-run", false, "")
}

func (a *App) runRelease(ctx context.Context, args []string) error {
	del := func(r []string) error {
		return a.confirmDelete(r, "release", "fenfa release delete <release-id> --yes", func(c *client.Client, id string) error { return c.DeleteRelease(ctx, id) })
	}
	list := func(r []string) error { return a.runReleaseList(ctx, r) }
	pub := func(r []string) error { return a.runReleasePublish(ctx, r) }
	return a.dispatch(args, "release", "fenfa release <list|parse|upload|publish|update|delete> [flags]", map[string]func([]string) error{
		"list": list, "ls": list, "parse": func(r []string) error { return a.runReleaseParse(ctx, r) },
		"upload": func(r []string) error { return a.runReleaseUpload(ctx, r) }, "publish": pub, "deploy": pub, "delete": del, "rm": del,
		"update": func(r []string) error { return a.runReleaseUpdate(ctx, r) },
	})
}

func (a *App) runReleaseUpdate(ctx context.Context, args []string) error {
	const usage = "fenfa release update <release-id> [--changelog <text> | --changelog-file <path>] [--channel <name>] [--min-os <version>]"
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: "+usage+"\nOmitted fields are unchanged; an empty value (e.g. --channel \"\") clears the field.")
		return nil
	}
	fs := flag.NewFlagSet("release update", flag.ContinueOnError)
	var changelog, changelogFile, channel, minOS optionalStringFlag
	fs.Var(&changelog, "changelog", "")
	fs.Var(&changelogFile, "changelog-file", "")
	fs.Var(&channel, "channel", "")
	fs.Var(&minOS, "min-os", "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: " + usage}
	}
	if changelog.set && changelogFile.set {
		return &UsageError{Code: "INVALID_ARGS", Message: "use either --changelog or --changelog-file, not both"}
	}
	if !changelog.set && !changelogFile.set && !channel.set && !minOS.set {
		return &UsageError{Code: "NO_UPDATES", Message: "specify at least one of --changelog, --changelog-file, --channel, --min-os"}
	}
	var in client.ReleaseUpdateInput
	if changelog.set {
		in.Changelog = &changelog.value
	}
	if changelogFile.set {
		notes, err := loadChangelog("", changelogFile.value)
		if err != nil {
			return err
		}
		in.Changelog = &notes
	}
	if channel.set {
		in.Channel = &channel.value
	}
	if minOS.set {
		in.MinOS = &minOS.value
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	rel, err := c.UpdateRelease(ctx, pos[0], in)
	if err != nil {
		return err
	}
	return a.emit(map[string]any{"release": rel}, "Updated release %s (%s build %d)\n", rel.ID, valueOrDash(rel.Version), rel.Build)
}

func (a *App) runReleaseList(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa release list <product-id-or-slug> [--platform <p>] [--variant <id>]")
		return nil
	}
	fs := flag.NewFlagSet("release list", flag.ContinueOnError)
	platFilter, varFilter := fs.String("platform", "", ""), fs.String("variant", "", "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release list <product-id-or-slug>"}
	}
	normPlat := ""
	if *platFilter != "" {
		if normPlat = NormalizePlatform(*platFilter); normPlat == "" {
			return &UsageError{Code: "INVALID_PLATFORM", Message: "unsupported platform " + *platFilter}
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
	var items []map[string]any
	var rows [][]any
	for _, v := range detail.Variants {
		if (normPlat != "" && NormalizePlatform(v.Platform) != normPlat) || (*varFilter != "" && v.ID != *varFilter) {
			continue
		}
		for _, r := range v.Releases {
			it := map[string]any{
				"id": r.ID, "variant_id": v.ID, "platform": v.Platform, "arch": v.Arch, "installer_type": v.InstallerType,
				"version": r.Version, "build": r.Build, "channel": r.Channel, "min_os": r.MinOS, "size_bytes": r.SizeBytes,
				"download_count": r.DownloadCount, "file_name": r.FileName, "created_at": r.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
			}
			if r.ProvisioningProfile != nil {
				it["provisioning_profile"] = r.ProvisioningProfile
			}
			items = append(items, it)
			rows = append(rows, []any{r.ID, v.Platform, valueOrDash(v.Arch), valueOrDash(r.Version), r.Build, r.DownloadCount, valueOrDash(r.FileName)})
		}
	}
	return a.emitTable(map[string]any{"product": detail.Product, "items": items, "total": len(items)},
		"No releases found.", "RELEASE ID\tPLATFORM\tARCH\tVERSION\tBUILD\tDOWNLOADS\tFILE", rows, "%s\t%s\t%s\t%s\t%d\t%d\t%s")
}

func (a *App) runReleaseParse(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa release parse <file> [--local]")
		return nil
	}
	fs := flag.NewFlagSet("release parse", flag.ContinueOnError)
	localOnly := fs.Bool("local", false, "")
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release parse <file> [--local]"}
	}
	st, err := os.Stat(pos[0])
	if err != nil {
		return &UsageError{Code: "FILE_NOT_FOUND", Message: err.Error()}
	}
	detected := DetectArtifact(pos[0])
	out := map[string]any{"file": pos[0], "size_bytes": st.Size(), "detected": detected}
	if ext := DetectFileExt(pos[0]); !*localOnly && (ext == ".ipa" || ext == ".apk") {
		c, _, err := a.newClient(true)
		if err != nil {
			return err
		}
		parsed, err := c.ParseApp(ctx, pos[0])
		if err != nil {
			return err
		}
		if _, ok := parsed["icon_base64"]; ok {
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
	fmt.Fprintf(tw, "File:\t%s (%d bytes)\nPlatform:\t%s\nArch:\t%s\nInstaller:\t%s\nVersion Hint:\t%s\n",
		detected.FileName, st.Size(), valueOrDash(detected.Platform), valueOrDash(detected.Arch), valueOrDash(detected.InstallerType), valueOrDash(detected.Version))
	if parsed, ok := out["parsed"].(map[string]any); ok {
		for _, k := range []string{"app_name", "bundle_id", "package_name", "version", "version_name", "build", "version_code", "min_os", "min_sdk"} {
			if v, exists := parsed[k]; exists && fmt.Sprint(v) != "" {
				fmt.Fprintf(tw, "Parsed %s:\t%v\n", k, v)
			}
		}
	}
	_ = tw.Flush()
	return nil
}

func useSmartUpload(noSmart bool, spec ArtifactSpec) bool {
	ext := DetectFileExt(spec.FilePath)
	return !noSmart && (spec.Platform == "ios" || spec.Platform == "android" || ext == ".ipa" || ext == ".apk")
}

func applySpecOverrides(s *ArtifactSpec, platform, arch, inst, source string) error {
	if platform != "" {
		if s.Platform = NormalizePlatform(platform); s.Platform == "" {
			return &UsageError{Code: "INVALID_PLATFORM", Message: "unsupported platform " + platform}
		}
		if source != "" {
			s.DetectedBy = source
		}
	}
	if arch != "" {
		s.Arch = NormalizeArch(arch)
	}
	if inst != "" {
		s.InstallerType = strings.ToLower(strings.TrimSpace(inst))
	}
	return nil
}

func (a *App) runReleaseUpload(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa release upload <file> (--variant <id> | --product <id|slug>) [flags]")
		return nil
	}
	fs := flag.NewFlagSet("release upload", flag.ContinueOnError)
	variantID, platform, arch, inst := fs.String("variant", "", ""), fs.String("platform", "", ""), fs.String("arch", "", ""), fs.String("installer-type", "", "")
	var meta releaseMetaFlags
	bindReleaseMetaFlags(fs, &meta)
	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return &UsageError{Code: "INVALID_ARGS", Message: "usage: fenfa release upload <file> (--variant <id> | --product <id|slug>) [flags]"}
	}
	if _, err := os.Stat(pos[0]); err != nil {
		return &UsageError{Code: "FILE_NOT_FOUND", Message: err.Error()}
	}
	notes, err := loadChangelog(meta.changelog, meta.changelogFile)
	if err != nil {
		return err
	}
	spec := DetectArtifact(pos[0])
	if err := applySpecOverrides(&spec, *platform, *arch, *inst, ""); err != nil {
		return err
	}
	applySharedReleaseDefaults(&spec, meta.version, meta.build, meta.channel, meta.minOS, notes)

	targetVID, prodRef := strings.TrimSpace(*variantID), strings.TrimSpace(meta.product)
	if targetVID == "" && prodRef == "" {
		return &UsageError{Code: "MISSING_TARGET", Message: "specify either --variant <variant-id> or --product <id|slug>"}
	}
	c, _, err := a.newClient(true)
	if err != nil {
		return err
	}
	productCreated, variantCreated := false, false
	if targetVID == "" {
		if spec.Platform == "" {
			return &UsageError{Code: "AMBIGUOUS_PLATFORM", Message: fmt.Sprintf("cannot infer platform for %q; pass --platform", spec.FileName)}
		}
		detail, err := c.GetProduct(ctx, prodRef)
		if err != nil {
			if !isAPIStatus(err, 404, nil) || !meta.createMissing {
				return err
			}
			if meta.dryRun {
				return a.outputUploadDryRun(spec, prodRef, "create", "create")
			}
			pub := false
			prod, cErr := c.CreateProduct(ctx, client.ProductCreateInput{Name: prodRef, Slug: prodRef, Published: &pub})
			if cErr != nil {
				return cErr
			}
			productCreated, detail = true, &client.ProductDetail{Product: *prod}
		}
		if m := MatchVariant(detail.Variants, spec); m != nil {
			targetVID = m.ID
		} else if !meta.createMissing {
			return &client.APIError{StatusCode: 404, Code: "VARIANT_NOT_FOUND", Message: fmt.Sprintf("no matching variant for %s/%s under %q", spec.Platform, valueOrDash(spec.Arch), detail.Product.Slug)}
		} else if meta.dryRun {
			return a.outputUploadDryRun(spec, detail.Product.Slug, "existing", "create")
		} else if v, cErr := createVariantForSpec(ctx, c, detail.Product, spec); cErr != nil {
			return cErr
		} else {
			targetVID, variantCreated = v.ID, true
		}
	}
	if meta.dryRun {
		return a.outputUploadDryRun(spec, prodRef, "existing", targetVID)
	}
	smart := useSmartUpload(meta.noSmart, spec)
	res, err := c.Upload(ctx, client.UploadRequest{
		VariantID: targetVID, FilePath: pos[0], Version: spec.Version, Build: spec.Build,
		Channel: spec.Channel, MinOS: spec.MinOS, Changelog: spec.Changelog, Smart: smart, OnProgress: a.progressPrinter(spec.FileName),
	})
	if err != nil {
		return err
	}
	a.finishProgress()
	if a.Global.JSON {
		a.writeJSON(map[string]any{"product_created": productCreated, "variant_created": variantCreated, "smart_upload": smart, "app": res.App, "release": res.Release, "urls": res.URLs})
		return nil
	}
	fmt.Fprintf(a.Stdout, "Uploaded %s -> release %s (%s build %d)\nPage URL:     %s\nRelease URL:  %s\nDownload URL: %s\n",
		spec.FileName, res.Release.ID, valueOrDash(res.Release.Version), res.Release.Build, res.URLs.Page, res.URLs.ReleasePage, res.URLs.Download)
	if res.URLs.IOSInstall != "" && res.App.Platform == "ios" {
		fmt.Fprintf(a.Stdout, "iOS Install:  %s\n", res.URLs.IOSInstall)
	}
	return nil
}

func createVariantForSpec(ctx context.Context, c *client.Client, product client.ProductSummary, s ArtifactSpec) (*client.Variant, error) {
	pub := true
	return c.CreateVariant(ctx, product.ID, client.VariantInput{
		Platform: s.Platform, Arch: s.Arch, InstallerType: s.InstallerType, Identifier: s.Identifier,
		DisplayName: firstNonEmpty(s.DisplayName, DefaultVariantDisplayName(product.Name, s)), MinOS: s.MinOS, Published: &pub,
	})
}

func (a *App) outputUploadDryRun(spec ArtifactSpec, productRef, productAction, variantAction string) error {
	return a.emit(
		map[string]any{"dry_run": true, "product": productRef, "product_action": productAction, "variant_action": variantAction, "artifact": spec},
		"[dry-run] Would upload %s (%s/%s %s) -> product=%s (%s), variant=%s\n",
		spec.FileName, spec.Platform, valueOrDash(spec.Arch), valueOrDash(spec.InstallerType), valueOrDash(productRef), productAction, variantAction,
	)
}

func loadPublishSpecs(manifest *ReleaseManifest, manifestBase, dirPath string, artifactFlags, posFiles []string, ver string, build int64, ch, minOS, notes string) ([]ArtifactSpec, error) {
	var specs []ArtifactSpec
	if manifest != nil {
		for _, ma := range manifest.Artifacts {
			fp := ma.File
			if !filepath.IsAbs(fp) {
				fp = filepath.Join(manifestBase, fp)
			}
			s := DetectArtifact(fp)
			if err := applySpecOverrides(&s, ma.Platform, ma.Arch, ma.InstallerType, "manifest"); err != nil {
				return nil, err
			}
			s.VariantID, s.DisplayName, s.Identifier = strings.TrimSpace(ma.VariantID), strings.TrimSpace(ma.DisplayName), strings.TrimSpace(ma.Identifier)
			s.MinOS, s.Version, s.Channel, s.Changelog = firstNonEmpty(ma.MinOS, minOS), firstNonEmpty(ma.Version, ver, s.Version), firstNonEmpty(ma.Channel, ch), firstNonEmpty(ma.Changelog, notes)
			if s.Build = ma.Build; s.Build == 0 {
				s.Build = build
			}
			specs = append(specs, s)
		}
	}
	if dirPath != "" {
		entries, err := os.ReadDir(dirPath)
		if err != nil {
			return nil, &UsageError{Code: "DIR_READ_ERROR", Message: err.Error()}
		}
		var names []string
		for _, e := range entries {
			if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && IsSupportedInstallerFile(e.Name()) {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			s := DetectArtifact(filepath.Join(dirPath, n))
			applySharedReleaseDefaults(&s, ver, build, ch, minOS, notes)
			specs = append(specs, s)
		}
	}
	for _, raw := range artifactFlags {
		s, err := ParseArtifactFlag(raw)
		if err != nil {
			return nil, err
		}
		applySharedReleaseDefaults(&s, ver, build, ch, minOS, notes)
		specs = append(specs, s)
	}
	for _, fp := range posFiles {
		s := DetectArtifact(fp)
		applySharedReleaseDefaults(&s, ver, build, ch, minOS, notes)
		specs = append(specs, s)
	}
	if len(specs) == 0 {
		return nil, &UsageError{Code: "NO_ARTIFACTS", Message: "no artifacts specified (pass file paths, --dir, --artifact, or --manifest)"}
	}
	for _, s := range specs {
		st, err := os.Stat(s.FilePath)
		if err != nil {
			return nil, &UsageError{Code: "FILE_NOT_FOUND", Message: fmt.Sprintf("artifact %q: %v", s.FilePath, err)}
		}
		if st.IsDir() {
			return nil, &UsageError{Code: "IS_DIRECTORY", Message: fmt.Sprintf("artifact %q is a directory (use --dir)", s.FilePath)}
		}
		if s.VariantID == "" && s.Platform == "" {
			return nil, &UsageError{Code: "AMBIGUOUS_PLATFORM", Message: fmt.Sprintf("cannot infer platform for %q; pass --artifact", s.FileName)}
		}
	}
	return specs, nil
}

func (a *App) runReleasePublish(ctx context.Context, args []string) error {
	if a.Global.Help {
		fmt.Fprintln(a.Stdout, "Usage: fenfa release publish [flags] [files...]")
		return nil
	}
	fs := flag.NewFlagSet("release publish", flag.ContinueOnError)
	productName, description, dirPath, manifestPath, makePublic := fs.String("product-name", "", ""), fs.String("description", "", ""), fs.String("dir", "", ""), fs.String("manifest", "", ""), fs.Bool("public", false, "")
	var meta releaseMetaFlags
	bindReleaseMetaFlags(fs, &meta)
	var artifactFlags stringSliceFlag
	fs.Var(&artifactFlags, "artifact", "")
	posFiles, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		return err
	}

	var manifest *ReleaseManifest
	manifestBase := ""
	if *manifestPath != "" {
		raw, err := os.ReadFile(*manifestPath)
		if err != nil {
			return &UsageError{Code: "MANIFEST_READ_ERROR", Message: err.Error()}
		}
		var m ReleaseManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return &UsageError{Code: "MANIFEST_PARSE_ERROR", Message: err.Error()}
		}
		manifest, manifestBase = &m, filepath.Dir(*manifestPath)
	}
	effProd, effName, effDesc := strings.TrimSpace(meta.product), strings.TrimSpace(*productName), *description
	effVer, effBuild, effChan, effMinOS := strings.TrimSpace(meta.version), meta.build, strings.TrimSpace(meta.channel), strings.TrimSpace(meta.minOS)
	effCreate, effPublic, effNotes, effNotesFile := meta.createMissing, *makePublic, meta.changelog, meta.changelogFile
	if manifest != nil {
		effProd, effName, effDesc = firstNonEmpty(effProd, manifest.Product), firstNonEmpty(effName, manifest.ProductName), firstNonEmpty(effDesc, manifest.Description)
		effVer, effChan, effMinOS = firstNonEmpty(effVer, manifest.Version), firstNonEmpty(effChan, manifest.Channel), firstNonEmpty(effMinOS, manifest.MinOS)
		if effBuild == 0 {
			effBuild = manifest.Build
		}
		effCreate, effPublic = effCreate || manifest.CreateMissing, effPublic || manifest.Public
		if effNotes == "" && effNotesFile == "" {
			effNotes, effNotesFile = manifest.Changelog, manifest.ChangelogFile
			if effNotesFile != "" && !filepath.IsAbs(effNotesFile) {
				effNotesFile = filepath.Join(manifestBase, effNotesFile)
			}
		}
	}
	if effProd == "" {
		return &UsageError{Code: "MISSING_PRODUCT", Message: "--product <id|slug> is required"}
	}
	sharedNotes, err := loadChangelog(effNotes, effNotesFile)
	if err != nil {
		return err
	}
	specs, err := loadPublishSpecs(manifest, manifestBase, *dirPath, artifactFlags, posFiles, effVer, effBuild, effChan, effMinOS, sharedNotes)
	if err != nil {
		return err
	}

	c, res, err := a.newClient(true)
	if err != nil {
		return err
	}
	productExists := true
	detail, err := c.GetProduct(ctx, effProd)
	if err != nil {
		if !isAPIStatus(err, 404, nil) {
			return err
		}
		productExists = false
		if !effCreate {
			return &client.APIError{StatusCode: 404, Code: "PRODUCT_NOT_FOUND", Message: fmt.Sprintf("product %q not found; pass --create-missing", effProd)}
		}
	}
	type plannedItem struct {
		Spec          ArtifactSpec `json:"artifact"`
		VariantAction string       `json:"variant_action"`
		VariantID     string       `json:"variant_id,omitempty"`
		SmartUpload   bool         `json:"smart_upload"`
	}
	var existingVariants []client.Variant
	if productExists && detail != nil {
		existingVariants = append(existingVariants, detail.Variants...)
	}
	planItems := make([]plannedItem, 0, len(specs))
	for _, s := range specs {
		smart := useSmartUpload(meta.noSmart, s)
		if s.VariantID != "" {
			planItems = append(planItems, plannedItem{s, "existing", s.VariantID, smart})
		} else if m := MatchVariant(existingVariants, s); m != nil {
			planItems = append(planItems, plannedItem{s, "existing", m.ID, smart})
		} else if effCreate {
			planItems = append(planItems, plannedItem{s, "create", "", smart})
		} else {
			return &client.APIError{StatusCode: 404, Code: "VARIANT_NOT_FOUND", Message: fmt.Sprintf("no variant matching %s/%s under %q; pass --create-missing", s.Platform, valueOrDash(s.Arch), effProd)}
		}
	}
	productAction := "existing"
	if !productExists {
		productAction = "create"
	}
	if meta.dryRun {
		if !a.Global.JSON {
			fmt.Fprintf(a.Stdout, "[dry-run] Product: %s (%s), publish_after=%v\n", effProd, productAction, effPublic)
		}
		rows := make([][]any, 0, len(planItems))
		for _, it := range planItems {
			rows = append(rows, []any{it.Spec.FileName, it.Spec.Platform, valueOrDash(it.Spec.Arch), valueOrDash(it.Spec.InstallerType), valueOrDash(it.Spec.Version), firstNonEmpty(it.VariantID, "<create>"), it.SmartUpload})
		}
		return a.emitTable(map[string]any{"dry_run": true, "product": effProd, "product_action": productAction, "will_publish_product": effPublic, "items": planItems}, "", "FILE\tPLATFORM\tARCH\tTYPE\tVERSION\tVARIANT\tSMART", rows, "%s\t%s\t%s\t%s\t%s\t%s\t%v")
	}

	productCreated := false
	var product client.ProductSummary
	if !productExists {
		pub := false
		in := client.ProductCreateInput{Name: firstNonEmpty(effName, effProd), Slug: effProd, Published: &pub}
		if effDesc != "" {
			in.Description = &effDesc
		}
		created, err := c.CreateProduct(ctx, in)
		if err != nil {
			return err
		}
		product, productCreated, existingVariants = *created, true, nil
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
	results := make([]publishItemResult, len(planItems))
	for i, it := range planItems {
		results[i] = publishItemResult{File: it.Spec.FileName, Platform: it.Spec.Platform, Arch: it.Spec.Arch, InstallerType: it.Spec.InstallerType, VariantID: it.VariantID}
		if results[i].VariantID == "" {
			if m := MatchVariant(existingVariants, it.Spec); m != nil {
				results[i].VariantID = m.ID
			} else if v, vErr := createVariantForSpec(ctx, c, product, it.Spec); vErr != nil {
				results[i].Error = "create variant: " + vErr.Error()
			} else {
				results[i].VariantID, results[i].VariantCreated = v.ID, true
				existingVariants = append(existingVariants, *v)
			}
		}
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, it := range planItems {
		if results[i].VariantID == "" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, item plannedItem, vid string) {
			defer func() { <-sem; wg.Done() }()
			var prog func(int64, int64)
			if len(planItems) == 1 {
				prog = a.progressPrinter(item.Spec.FileName)
			}
			up, upErr := c.Upload(ctx, client.UploadRequest{
				VariantID: vid, FilePath: item.Spec.FilePath, Version: item.Spec.Version, Build: item.Spec.Build,
				Channel: item.Spec.Channel, MinOS: item.Spec.MinOS, Changelog: item.Spec.Changelog, Smart: item.SmartUpload, OnProgress: prog,
			})
			if prog != nil {
				a.finishProgress()
			}
			if upErr != nil {
				results[idx].Error = upErr.Error()
				return
			}
			results[idx].Success, results[idx].ReleaseID, results[idx].Version, results[idx].Build = true, up.Release.ID, up.Release.Version, up.Release.Build
			results[idx].DownloadURL, results[idx].ReleaseURL = up.URLs.Download, up.URLs.ReleasePage
			if item.Spec.Platform == "ios" {
				results[idx].IOSInstallURL = up.URLs.IOSInstall
			}
		}(i, it, results[i].VariantID)
	}
	wg.Wait()

	succeeded, failed := 0, 0
	for _, r := range results {
		if r.Success {
			succeeded++
		} else {
			failed++
		}
	}
	var publishErr error
	if effPublic && failed == 0 && !product.Published {
		pub := true
		if updated, err := c.UpdateProduct(ctx, product.ID, client.ProductUpdateInput{Published: &pub}); err != nil {
			publishErr = &PartialError{Code: "PRODUCT_PUBLISH_FAILED", Message: fmt.Sprintf("all artifacts uploaded, but publication could not be confirmed: %v; retry only `fenfa product publish %s`", err, product.ID)}
		} else {
			product = *updated
		}
	}
	pageURL := res.Server + "/products/" + product.Slug
	summary := map[string]any{"product": product, "product_created": productCreated, "product_published": product.Published, "page_url": pageURL, "total": len(results), "succeeded": succeeded, "failed": failed, "results": results}
	if a.Global.JSON {
		a.writeJSONResult(failed == 0 && publishErr == nil, summary)
	} else {
		fmt.Fprintf(a.Stdout, "Product: %s (%s) — %s\nPublished: %v | Uploaded: %d/%d\n\n", product.Name, product.ID, pageURL, product.Published, succeeded, len(results))
		rows := make([][]any, 0, len(results))
		for _, r := range results {
			st, det := "OK", r.DownloadURL
			if !r.Success {
				st, det = "FAIL", r.Error
			}
			rows = append(rows, []any{st, r.Platform, valueOrDash(r.Arch), valueOrDash(r.ReleaseID), valueOrDash(r.Version), r.File, det})
		}
		_ = a.emitTable(nil, "", "STATUS\tPLATFORM\tARCH\tRELEASE\tVERSION\tFILE\tDETAIL", rows, "%s\t%s\t%s\t%s\t%s\t%s\t%s")
	}
	if failed > 0 && succeeded > 0 {
		return &PartialError{Code: "PARTIAL_PUBLISH", Message: fmt.Sprintf("%d of %d artifacts failed to upload", failed, len(results))}
	}
	if failed > 0 {
		return &client.APIError{StatusCode: 500, Code: "PUBLISH_FAILED", Message: fmt.Sprintf("all %d artifacts failed to upload", failed)}
	}
	return publishErr
}

func applySharedReleaseDefaults(s *ArtifactSpec, version string, build int64, channel, minOS, changelog string) {
	s.Version, s.Channel, s.MinOS, s.Changelog = firstNonEmpty(version, s.Version), firstNonEmpty(channel, s.Channel), firstNonEmpty(minOS, s.MinOS), firstNonEmpty(changelog, s.Changelog)
	if build > 0 {
		s.Build = build
	}
}

func loadChangelog(inline, filePath string) (string, error) {
	if filePath == "" {
		return inline, nil
	}
	b, err := os.ReadFile(filePath)
	if err != nil {
		return "", &UsageError{Code: "CHANGELOG_READ_ERROR", Message: err.Error()}
	}
	return strings.TrimSpace(string(b)), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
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
		if total > 0 {
			if pct := sent * 100 / total; pct != lastPct && (pct == 100 || pct-lastPct >= 10) {
				lastPct = pct
				fmt.Fprintf(a.Stderr, "\rUploading %s: %d%% (%d/%d bytes)", label, pct, sent, total)
			}
		}
	}
}

func (a *App) finishProgress() {
	if !a.Global.JSON && !a.Global.Quiet {
		fmt.Fprintln(a.Stderr)
	}
}

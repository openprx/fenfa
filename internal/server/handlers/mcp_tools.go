package handlers

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/server/middleware"
	"github.com/openprx/fenfa/internal/store"
	"github.com/openprx/fenfa/skills"
)

type mcpCreateProductInput struct {
	Name        string `json:"name" jsonschema:"Product display name"`
	Slug        string `json:"slug,omitempty" jsonschema:"Optional public URL slug"`
	Description string `json:"description,omitempty" jsonschema:"Optional product description"`
}

type mcpProductReceipt struct {
	ID        string `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	Published bool   `json:"published"`
	PageURL   string `json:"page_url"`
}

type mcpEnsureVariantInput struct {
	Product       string `json:"product" jsonschema:"Product ID or slug"`
	Platform      string `json:"platform" jsonschema:"ios, android, macos, windows, or linux"`
	Arch          string `json:"arch,omitempty"`
	InstallerType string `json:"installer_type,omitempty"`
	Identifier    string `json:"identifier,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
}

type mcpVariantOutput struct {
	ID            string `json:"id"`
	ProductID     string `json:"product_id"`
	Platform      string `json:"platform"`
	Identifier    string `json:"identifier,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	Arch          string `json:"arch,omitempty"`
	InstallerType string `json:"installer_type,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
	Published     bool   `json:"published"`
	SortOrder     int    `json:"sort_order"`
}

type mcpProductInput struct {
	Product string `json:"product" jsonschema:"Product ID or slug"`
}

type mcpReleaseOutput struct {
	ID            string    `json:"id"`
	VariantID     string    `json:"variant_id"`
	Version       string    `json:"version"`
	Build         int64     `json:"build"`
	Channel       string    `json:"channel,omitempty"`
	MinOS         string    `json:"min_os,omitempty"`
	Changelog     string    `json:"changelog,omitempty"`
	DownloadCount int64     `json:"download_count"`
	SizeBytes     int64     `json:"size_bytes"`
	CreatedAt     time.Time `json:"created_at"`
	DownloadURL   string    `json:"download_url,omitempty"`
	ReleaseURL    string    `json:"release_url,omitempty"`
	IOSInstallURL string    `json:"ios_install_url,omitempty"`
}

type mcpInspectVariant struct {
	mcpVariantOutput
	Releases []mcpReleaseOutput `json:"releases"`
}

type mcpInspectOutput struct {
	Product  mcpProductReceipt   `json:"product"`
	Variants []mcpInspectVariant `json:"variants"`
}

type mcpListProductsInput struct {
	Query     string `json:"q,omitempty" jsonschema:"Optional substring of the product name or slug"`
	Published string `json:"published,omitempty" jsonschema:"Optional filter: true or false"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Page size, 1-200 (default 50)"`
	Offset    int    `json:"offset,omitempty"`
}

type mcpListOutput struct {
	Items []gin.H `json:"items"`
	Total int64   `json:"total"`
}

type mcpUpdateProductInput struct {
	Product        string  `json:"product" jsonschema:"Product ID or slug"`
	Name           string  `json:"name,omitempty"`
	Slug           string  `json:"slug,omitempty" jsonschema:"New public URL slug; must be unused"`
	Description    *string `json:"description,omitempty" jsonschema:"New description; an empty string clears it"`
	RetainReleases *int    `json:"retain_releases,omitempty" jsonschema:"Keep only the newest N releases per variant (0-1000; 0 keeps all). Older releases are deleted after the next upload"`
}

type mcpUpdateVariantInput struct {
	Variant     string `json:"variant" jsonschema:"Variant ID"`
	DisplayName string `json:"display_name,omitempty"`
	MinOS       string `json:"min_os,omitempty"`
	Published   *bool  `json:"published,omitempty" jsonschema:"false hides this variant from the public page"`
	SortOrder   *int   `json:"sort_order,omitempty"`
}

type mcpUpdateReleaseInput struct {
	Release   string  `json:"release" jsonschema:"Release ID"`
	Changelog *string `json:"changelog,omitempty" jsonschema:"Omit to keep; an empty string clears"`
	Channel   *string `json:"channel,omitempty" jsonschema:"Omit to keep; an empty string clears"`
	MinOS     *string `json:"min_os,omitempty" jsonschema:"Omit to keep; an empty string clears"`
}

type mcpDeleteInput struct {
	Target  string `json:"target" jsonschema:"ID of the resource to delete (a product also accepts its slug)"`
	Confirm string `json:"confirm" jsonschema:"Repeat the resource's exact ID (prd_/var_/rel_...) as returned by fenfa_inspect_product, only after the user explicitly asked to delete it"`
}

type mcpDeleteOutput struct {
	Deleted string `json:"deleted"`
}

type mcpListEventsInput struct {
	Type      string `json:"type,omitempty" jsonschema:"Event type, such as download or install"`
	VariantID string `json:"variant_id,omitempty"`
	ReleaseID string `json:"release_id,omitempty"`
	From      string `json:"from,omitempty" jsonschema:"Start date YYYY-MM-DD (inclusive)"`
	To        string `json:"to,omitempty" jsonschema:"End date YYYY-MM-DD (inclusive)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Page size, 1-200 (default 50)"`
	Offset    int    `json:"offset,omitempty"`
}

type mcpListDevicesInput struct {
	VariantID string `json:"variant_id,omitempty" jsonschema:"Only devices bound to this iOS variant"`
	Query     string `json:"q,omitempty" jsonschema:"Substring of the UDID, device name, model, or OS version"`
	From      string `json:"from,omitempty" jsonschema:"Bound on or after YYYY-MM-DD"`
	To        string `json:"to,omitempty" jsonschema:"Bound on or before YYYY-MM-DD"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Page size, 1-200 (default 50)"`
	Offset    int    `json:"offset,omitempty"`
}

const mcpInstructions = `Fenfa distributes app builds. Find products with fenfa_list_products, then read one with fenfa_inspect_product.
Binaries cannot be uploaded over MCP: create the product and variant here, upload from the build host with
"fenfa release upload <file> --variant <id> --json", then verify with fenfa_inspect_product.
Publishing, unpublishing, and deleting change what testers see; do them only when the user asks.
Read the fenfa://skill resource for the complete operating rules.`

const releaseWorkflowPrompt = `Publish a new build of the Fenfa product %q%s.

1. Call fenfa_list_products to check whether the product exists; create it with fenfa_create_product only if it does not.
2. For each build file, call fenfa_ensure_variant with the platform, architecture, and installer type, and note the returned variant ID.
3. On the build host, upload each file with: fenfa release upload <file> --variant <variant-id> --json
   (or preview a whole batch with: fenfa release publish <files...> --product <slug> --dry-run --json).
4. Call fenfa_inspect_product and confirm every variant has the expected version and build.
5. Ask the user before calling fenfa_publish_product; report the page URL it returns.`

// mcpCreateMu serializes find-or-create so concurrent calls cannot create
// duplicate variants.
var mcpCreateMu sync.Mutex

// NewMCPServer builds the tool set for one caller. Admin tokens also get the
// device and event tools; personal tokens see only their granted products.
func NewMCPServer(db *gorm.DB, cfg *config.Config, principal *middleware.Principal) *mcp.Server {
	t := &mcpProductTools{db: db, cfg: cfg, principal: principal}
	srv := mcp.NewServer(&mcp.Implementation{Name: "fenfa", Title: "Fenfa Distribution", Version: "2"},
		&mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{}, Instructions: mcpInstructions})
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	isDestructive := true
	destructive := &mcp.ToolAnnotations{DestructiveHint: &isDestructive}
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_list_products", Description: "List or search products you can access, with variant counts, platforms, downloads, and the latest version.", Annotations: readOnly}, t.list)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_inspect_product", Description: "Inspect a product, including empty variants and every release with download counts, channel, changelog, and links.", Annotations: readOnly}, t.inspect)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_create_product", Description: "Create a new unpublished product. An occupied slug receives a numeric suffix; use the returned slug."}, t.create)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_ensure_variant", Description: "Find or create a platform variant keyed by platform, architecture, installer type, and identifier. Use the returned ID to upload an artifact with the Fenfa CLI.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.ensureVariant)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_update_product", Description: "Change a product's name, slug, description, or release retention. Omitted fields are kept.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.updateProduct)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_update_variant", Description: "Change a variant's display name, minimum OS, visibility, or sort order. Omitted fields are kept.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.updateVariant)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_update_release", Description: "Change a release's changelog, channel, or minimum OS. Omitted fields are kept; an empty string clears a field.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.updateRelease)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_publish_product", Description: "Make the product's install page public; it lists published variants that have at least one release. Fails when no such variant exists. Call only after the user authorizes it.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.publish)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_unpublish_product", Description: "Hide the product's install page from the public. Releases are kept.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.unpublish)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_delete_product", Description: "Permanently delete a product with all variants, releases, and stored files. Irreversible: call only when the user explicitly asked, and pass the product ID again as confirm.", Annotations: destructive}, t.deleteProduct)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_delete_variant", Description: "Permanently delete a variant with all its releases and stored files. Irreversible: call only when the user explicitly asked, and pass the variant ID again as confirm.", Annotations: destructive}, t.deleteVariant)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_delete_release", Description: "Permanently delete one release and its stored file. Irreversible: call only when the user explicitly asked, and pass the release ID again as confirm.", Annotations: destructive}, t.deleteRelease)
	if principal.Admin {
		mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_list_events", Description: "List distribution events (views, downloads, installs), newest first. Results include client IP and user agent.", Annotations: readOnly}, t.listEvents)
		mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_list_devices", Description: "List iOS devices that bound a UDID, newest first, with Apple registration status.", Annotations: readOnly}, t.listDevices)
	}
	srv.AddResource(&mcp.Resource{URI: "fenfa://skill", Name: "fenfa-skill", Title: "Fenfa Agent Skill", Description: "Operating rules for Fenfa agents (SKILL.md)", MIMEType: "text/markdown"},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			data, err := fs.ReadFile(skills.FS, "fenfa/SKILL.md")
			if err != nil {
				return nil, err
			}
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "fenfa://skill", MIMEType: "text/markdown", Text: string(data)}}}, nil
		})
	srv.AddPrompt(&mcp.Prompt{Name: "fenfa_release_workflow", Title: "Publish a build", Description: "Step-by-step plan to create, upload, verify, and publish a build with MCP and the Fenfa CLI.",
		Arguments: []*mcp.PromptArgument{{Name: "product", Description: "Product name or slug", Required: true}, {Name: "version", Description: "Version being released"}}},
		func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			product := strings.TrimSpace(req.Params.Arguments["product"])
			if product == "" {
				return nil, errors.New("product is required")
			}
			version := ""
			if v := strings.TrimSpace(req.Params.Arguments["version"]); v != "" {
				version = " (version " + v + ")"
			}
			return &mcp.GetPromptResult{Description: "Publish a Fenfa build", Messages: []*mcp.PromptMessage{
				{Role: "user", Content: &mcp.TextContent{Text: fmt.Sprintf(releaseWorkflowPrompt, product, version)}},
			}}, nil
		})
	return srv
}

type mcpProductTools struct {
	db        *gorm.DB
	cfg       *config.Config
	principal *middleware.Principal
}

func mcpPage(limit, offset int) (int, int, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 200 || offset < 0 {
		return 0, 0, errors.New("limit must be 1-200 and offset must not be negative")
	}
	return limit, offset, nil
}

func (t *mcpProductTools) domains() publicDomains { return publicDomainsForRequest(t.db, t.cfg, nil) }

func (t *mcpProductTools) list(ctx context.Context, _ *mcp.CallToolRequest, in mcpListProductsInput) (*mcp.CallToolResult, mcpListOutput, error) {
	limit, offset, err := mcpPage(in.Limit, in.Offset)
	if err != nil {
		return nil, mcpListOutput{}, err
	}
	items, total, err := listAdminProducts(t.db.WithContext(ctx), t.principal, productListFilter{Query: strings.TrimSpace(in.Query), Published: in.Published, Limit: limit, Offset: offset})
	if err != nil {
		return nil, mcpListOutput{}, err
	}
	primary := t.domains().Primary
	for _, item := range items {
		item["page_url"] = primary + "/products/" + coalesceFirstNonEmpty(item["slug"].(string), item["id"].(string))
		delete(item, "icon_url")
	}
	return nil, mcpListOutput{Items: items, Total: total}, nil
}

func (t *mcpProductTools) create(ctx context.Context, _ *mcp.CallToolRequest, in mcpCreateProductInput) (*mcp.CallToolResult, mcpProductReceipt, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, mcpProductReceipt{}, errors.New("name is required")
	}
	db := t.db.WithContext(ctx)
	mcpCreateMu.Lock()
	p, err := createAdminProduct(db, adminProductInput{Name: name, Slug: in.Slug, Description: &in.Description}, false, t.principal.TokenID)
	mcpCreateMu.Unlock()
	if err != nil {
		return nil, mcpProductReceipt{}, err
	}
	if t.principal.TokenID != "" {
		t.principal.Products[p.ID] = true
	}
	return nil, productReceipt(t.domains(), p), nil
}

func (t *mcpProductTools) ensureVariant(ctx context.Context, _ *mcp.CallToolRequest, in mcpEnsureVariantInput) (*mcp.CallToolResult, mcpVariantOutput, error) {
	input := adminVariantInput{
		Platform: strings.ToLower(strings.TrimSpace(in.Platform)), Arch: strings.ToLower(strings.TrimSpace(in.Arch)),
		InstallerType: strings.ToLower(strings.TrimSpace(in.InstallerType)), Identifier: strings.TrimSpace(in.Identifier),
		DisplayName: strings.TrimSpace(in.DisplayName), MinOS: strings.TrimSpace(in.MinOS),
	}
	if !isValidPlatform(input.Platform) {
		return nil, mcpVariantOutput{}, errors.New("platform must be ios, android, macos, windows, or linux")
	}
	var v store.Variant
	mcpCreateMu.Lock()
	defer mcpCreateMu.Unlock()
	err := t.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := t.product(tx, in.Product)
		if err != nil {
			return err
		}
		err = tx.Where("product_id = ? AND lower(platform) = ? AND lower(COALESCE(arch, '')) = ? AND lower(COALESCE(installer_type, '')) = ? AND COALESCE(identifier, '') = ?",
			p.ID, input.Platform, input.Arch, input.InstallerType, input.Identifier).
			Order("created_at asc, id asc").First(&v).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		v, err = createAdminVariant(tx, p, input, true)
		return err
	})
	if err != nil {
		return nil, mcpVariantOutput{}, err
	}
	return nil, variantOutput(v), nil
}

func (t *mcpProductTools) inspect(ctx context.Context, _ *mcp.CallToolRequest, in mcpProductInput) (*mcp.CallToolResult, mcpInspectOutput, error) {
	db := t.db.WithContext(ctx)
	p, err := t.product(db, in.Product)
	if err != nil {
		return nil, mcpInspectOutput{}, err
	}
	variants, releases, _, err := loadProductTree(db, p.ID, false)
	if err != nil {
		return nil, mcpInspectOutput{}, err
	}
	domains := t.domains()
	out := mcpInspectOutput{Product: productReceipt(domains, p), Variants: make([]mcpInspectVariant, 0, len(variants))}
	for _, v := range variants {
		item := mcpInspectVariant{mcpVariantOutput: variantOutput(v), Releases: []mcpReleaseOutput{}}
		for _, r := range releases[v.ID] {
			a := releaseActions(productPathKey(p), v.Platform, domains, r.ID, "")
			rel := releaseOutput(r)
			rel.DownloadURL, rel.ReleaseURL, rel.IOSInstallURL = a.Download, a.ReleasePage, a.IOSInstall
			item.Releases = append(item.Releases, rel)
		}
		out.Variants = append(out.Variants, item)
	}
	return nil, out, nil
}

func (t *mcpProductTools) updateProduct(ctx context.Context, _ *mcp.CallToolRequest, in mcpUpdateProductInput) (*mcp.CallToolResult, mcpProductReceipt, error) {
	db := t.db.WithContext(ctx)
	p, err := t.product(db, in.Product)
	if err != nil {
		return nil, mcpProductReceipt{}, err
	}
	if strings.TrimSpace(in.Name) == "" && in.Slug == "" && in.Description == nil && in.RetainReleases == nil {
		return nil, mcpProductReceipt{}, errors.New("specify at least one of name, slug, description, retain_releases")
	}
	if err := updateProductFields(db, &p, adminProductInput{Name: in.Name, Slug: in.Slug, Description: in.Description, RetainReleases: in.RetainReleases}); err != nil {
		return nil, mcpProductReceipt{}, err
	}
	return nil, productReceipt(t.domains(), p), nil
}

func (t *mcpProductTools) updateVariant(ctx context.Context, _ *mcp.CallToolRequest, in mcpUpdateVariantInput) (*mcp.CallToolResult, mcpVariantOutput, error) {
	db := t.db.WithContext(ctx)
	v, err := t.variant(db, in.Variant)
	if err != nil {
		return nil, mcpVariantOutput{}, err
	}
	updates := variantFieldUpdates(adminVariantInput{DisplayName: strings.TrimSpace(in.DisplayName), MinOS: strings.TrimSpace(in.MinOS), Published: in.Published, SortOrder: in.SortOrder})
	if len(updates) == 0 {
		return nil, mcpVariantOutput{}, errors.New("specify at least one of display_name, min_os, published, sort_order")
	}
	if err := db.Model(&v).Updates(updates).Error; err != nil {
		return nil, mcpVariantOutput{}, err
	}
	if err := db.Where("id = ?", v.ID).First(&v).Error; err != nil {
		return nil, mcpVariantOutput{}, err
	}
	return nil, variantOutput(v), nil
}

func (t *mcpProductTools) updateRelease(ctx context.Context, _ *mcp.CallToolRequest, in mcpUpdateReleaseInput) (*mcp.CallToolResult, mcpReleaseOutput, error) {
	db := t.db.WithContext(ctx)
	r, err := t.release(db, in.Release)
	if err != nil {
		return nil, mcpReleaseOutput{}, err
	}
	updates, err := releaseFieldUpdates(adminReleaseUpdateInput{Changelog: in.Changelog, Channel: in.Channel, MinOS: in.MinOS})
	if err != nil {
		return nil, mcpReleaseOutput{}, err
	}
	if err := db.Model(&r).Updates(updates).Error; err != nil {
		return nil, mcpReleaseOutput{}, err
	}
	if err := db.Where("id = ?", r.ID).First(&r).Error; err != nil {
		return nil, mcpReleaseOutput{}, err
	}
	return nil, releaseOutput(r), nil
}

func (t *mcpProductTools) publish(ctx context.Context, _ *mcp.CallToolRequest, in mcpProductInput) (*mcp.CallToolResult, mcpProductReceipt, error) {
	db := t.db.WithContext(ctx)
	p, err := t.product(db, in.Product)
	if err != nil {
		return nil, mcpProductReceipt{}, err
	}
	var installable int64
	if err := db.Model(&store.Release{}).Joins("INNER JOIN variants ON variants.id = releases.variant_id").
		Where("variants.product_id = ? AND variants.published = ?", p.ID, true).Count(&installable).Error; err != nil {
		return nil, mcpProductReceipt{}, err
	}
	if installable == 0 {
		return nil, mcpProductReceipt{}, errors.New("product has no published variant with a release; upload a build before publishing")
	}
	return t.setPublished(db, p, true)
}

func (t *mcpProductTools) unpublish(ctx context.Context, _ *mcp.CallToolRequest, in mcpProductInput) (*mcp.CallToolResult, mcpProductReceipt, error) {
	db := t.db.WithContext(ctx)
	p, err := t.product(db, in.Product)
	if err != nil {
		return nil, mcpProductReceipt{}, err
	}
	return t.setPublished(db, p, false)
}

func (t *mcpProductTools) setPublished(db *gorm.DB, p store.Product, published bool) (*mcp.CallToolResult, mcpProductReceipt, error) {
	if p.Published != published {
		if err := updateAdminProduct(db, &p, map[string]any{"published": published}); err != nil {
			return nil, mcpProductReceipt{}, err
		}
	}
	return nil, productReceipt(t.domains(), p), nil
}

func checkConfirm(id, confirm string) error {
	if strings.TrimSpace(confirm) != id {
		return fmt.Errorf("confirm must exactly equal the resource ID %q; ask the user before deleting", id)
	}
	return nil
}

func (t *mcpProductTools) deleteProduct(ctx context.Context, _ *mcp.CallToolRequest, in mcpDeleteInput) (*mcp.CallToolResult, mcpDeleteOutput, error) {
	db := t.db.WithContext(ctx)
	p, err := t.product(db, in.Target)
	if err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	if err := checkConfirm(p.ID, in.Confirm); err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	if err := deleteProductCascade(db, p); err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	return nil, mcpDeleteOutput{Deleted: p.ID}, nil
}

func (t *mcpProductTools) deleteVariant(ctx context.Context, _ *mcp.CallToolRequest, in mcpDeleteInput) (*mcp.CallToolResult, mcpDeleteOutput, error) {
	db := t.db.WithContext(ctx)
	v, err := t.variant(db, in.Target)
	if err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	if err := checkConfirm(v.ID, in.Confirm); err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	if err := deleteVariantCascade(db, v); err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	return nil, mcpDeleteOutput{Deleted: v.ID}, nil
}

func (t *mcpProductTools) deleteRelease(ctx context.Context, _ *mcp.CallToolRequest, in mcpDeleteInput) (*mcp.CallToolResult, mcpDeleteOutput, error) {
	db := t.db.WithContext(ctx)
	r, err := t.release(db, in.Target)
	if err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	if err := checkConfirm(r.ID, in.Confirm); err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	if err := deleteReleaseCascade(db, r); err != nil {
		return nil, mcpDeleteOutput{}, err
	}
	return nil, mcpDeleteOutput{Deleted: r.ID}, nil
}

func (t *mcpProductTools) listEvents(ctx context.Context, _ *mcp.CallToolRequest, in mcpListEventsInput) (*mcp.CallToolResult, mcpListOutput, error) {
	limit, offset, err := mcpPage(in.Limit, in.Offset)
	if err != nil {
		return nil, mcpListOutput{}, err
	}
	items, total, err := listEvents(t.db.WithContext(ctx), eventFilter{VariantID: in.VariantID, ReleaseID: in.ReleaseID, Type: in.Type, From: in.From, To: in.To}, limit, offset)
	if err != nil {
		return nil, mcpListOutput{}, err
	}
	return nil, mcpListOutput{Items: items, Total: total}, nil
}

func (t *mcpProductTools) listDevices(ctx context.Context, _ *mcp.CallToolRequest, in mcpListDevicesInput) (*mcp.CallToolResult, mcpListOutput, error) {
	limit, offset, err := mcpPage(in.Limit, in.Offset)
	if err != nil {
		return nil, mcpListOutput{}, err
	}
	items, total, err := listIOSDevices(t.db.WithContext(ctx), deviceFilter{VariantID: in.VariantID, Query: in.Query, From: in.From, To: in.To}, limit, offset)
	if err != nil {
		return nil, mcpListOutput{}, err
	}
	return nil, mcpListOutput{Items: items, Total: total}, nil
}

// product finds a product the caller may access. Inaccessible products are
// reported as not found so their existence is not revealed.
func (t *mcpProductTools) product(db *gorm.DB, key string) (store.Product, error) {
	if strings.TrimSpace(key) == "" {
		return store.Product{}, errors.New("product ID or slug is required")
	}
	p, err := findAdminProduct(db, key)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !t.principal.CanAccessProduct(p.ID)) {
		return store.Product{}, errors.New("product not found")
	}
	return p, err
}

func (t *mcpProductTools) variant(db *gorm.DB, id string) (store.Variant, error) {
	var v store.Variant
	err := db.Where("id = ?", strings.TrimSpace(id)).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !t.principal.CanAccessProduct(v.ProductID)) {
		return store.Variant{}, errors.New("variant not found")
	}
	return v, err
}

func (t *mcpProductTools) release(db *gorm.DB, id string) (store.Release, error) {
	var r store.Release
	if err := db.Where("id = ?", strings.TrimSpace(id)).First(&r).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return store.Release{}, errors.New("release not found")
		}
		return store.Release{}, err
	}
	if _, err := t.variant(db, r.VariantID); err != nil {
		return store.Release{}, errors.New("release not found")
	}
	return r, nil
}

func productReceipt(domains publicDomains, p store.Product) mcpProductReceipt {
	return mcpProductReceipt{ID: p.ID, Slug: p.Slug, Name: p.Name, Published: p.Published, PageURL: domains.Primary + "/products/" + productPathKey(p)}
}

func variantOutput(v store.Variant) mcpVariantOutput {
	return mcpVariantOutput{
		ID: v.ID, ProductID: v.ProductID, Platform: v.Platform, Identifier: v.Identifier,
		DisplayName: v.DisplayName, Arch: v.Arch, InstallerType: v.InstallerType, MinOS: v.MinOS, Published: v.Published, SortOrder: v.SortOrder,
	}
}

func releaseOutput(r store.Release) mcpReleaseOutput {
	return mcpReleaseOutput{
		ID: r.ID, VariantID: r.VariantID, Version: r.Version, Build: r.Build, Channel: r.Channel, MinOS: r.MinOS,
		Changelog: r.Changelog, DownloadCount: r.DownloadCount, SizeBytes: r.SizeBytes, CreatedAt: r.CreatedAt,
	}
}

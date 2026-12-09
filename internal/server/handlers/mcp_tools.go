package handlers

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"

	"github.com/openprx/fenfa/internal/config"
	"github.com/openprx/fenfa/internal/store"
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
}

type mcpProductInput struct {
	Product string `json:"product" jsonschema:"Product ID or slug"`
}

type mcpReleaseOutput struct {
	ID            string `json:"id"`
	Version       string `json:"version"`
	Build         int64  `json:"build"`
	DownloadURL   string `json:"download_url"`
	ReleaseURL    string `json:"release_url"`
	IOSInstallURL string `json:"ios_install_url,omitempty"`
}

type mcpInspectVariant struct {
	mcpVariantOutput
	Releases []mcpReleaseOutput `json:"releases"`
}

type mcpInspectOutput struct {
	Product  mcpProductReceipt   `json:"product"`
	Variants []mcpInspectVariant `json:"variants"`
}

func NewMCPServer(db *gorm.DB, cfg *config.Config) *mcp.Server {
	t := &mcpProductTools{db: db, cfg: cfg}
	srv := mcp.NewServer(&mcp.Implementation{Name: "fenfa", Title: "Fenfa Distribution", Version: "1"}, &mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{}})
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_create_product", Description: "Create a new unpublished product. An occupied slug receives a numeric suffix; use the returned slug."}, t.create)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_ensure_variant", Description: "Find or create a platform variant keyed by platform, architecture, installer type, and identifier. Use the returned ID to upload an artifact with the Fenfa CLI.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.ensureVariant)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_inspect_product", Description: "Inspect a product, including empty variants and versioned release links.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, t.inspect)
	mcp.AddTool(srv, &mcp.Tool{Name: "fenfa_publish_product", Description: "Make the product's enabled variants publicly accessible and return its installation page.", Annotations: &mcp.ToolAnnotations{IdempotentHint: true}}, t.publish)
	return srv
}

type mcpProductTools struct {
	db       *gorm.DB
	cfg      *config.Config
	createMu sync.Mutex
}

func (t *mcpProductTools) create(ctx context.Context, _ *mcp.CallToolRequest, in mcpCreateProductInput) (*mcp.CallToolResult, mcpProductReceipt, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, mcpProductReceipt{}, errors.New("name is required")
	}
	db := t.db.WithContext(ctx)
	t.createMu.Lock()
	p, err := createAdminProduct(db, adminProductInput{Name: name, Slug: in.Slug, Description: &in.Description}, false)
	t.createMu.Unlock()
	if err != nil {
		return nil, mcpProductReceipt{}, err
	}
	return nil, productReceipt(publicDomainsForRequest(db, t.cfg, nil), p), nil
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
	t.createMu.Lock()
	defer t.createMu.Unlock()
	err := t.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := findMCPProduct(tx, in.Product)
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
	p, err := findMCPProduct(db, in.Product)
	if err != nil {
		return nil, mcpInspectOutput{}, err
	}
	variants, releases, _, err := loadProductTree(db, p.ID, false)
	if err != nil {
		return nil, mcpInspectOutput{}, err
	}
	domains := publicDomainsForRequest(db, t.cfg, nil)
	out := mcpInspectOutput{Product: productReceipt(domains, p), Variants: make([]mcpInspectVariant, 0, len(variants))}
	for _, v := range variants {
		item := mcpInspectVariant{mcpVariantOutput: variantOutput(v), Releases: []mcpReleaseOutput{}}
		for _, r := range releases[v.ID] {
			a := releaseActions(productPathKey(p), v.Platform, domains, r.ID)
			item.Releases = append(item.Releases, mcpReleaseOutput{ID: r.ID, Version: r.Version, Build: r.Build, DownloadURL: a.Download, ReleaseURL: a.ReleasePage, IOSInstallURL: a.IOSInstall})
		}
		out.Variants = append(out.Variants, item)
	}
	return nil, out, nil
}

func (t *mcpProductTools) publish(ctx context.Context, _ *mcp.CallToolRequest, in mcpProductInput) (*mcp.CallToolResult, mcpProductReceipt, error) {
	db := t.db.WithContext(ctx)
	p, err := findMCPProduct(db, in.Product)
	if err != nil {
		return nil, mcpProductReceipt{}, err
	}
	if !p.Published {
		if err := updateAdminProduct(db, &p, map[string]any{"published": true}); err != nil {
			return nil, mcpProductReceipt{}, err
		}
	}
	return nil, productReceipt(publicDomainsForRequest(db, t.cfg, nil), p), nil
}

func findMCPProduct(db *gorm.DB, key string) (store.Product, error) {
	if strings.TrimSpace(key) == "" {
		return store.Product{}, errors.New("product ID or slug is required")
	}
	p, err := findAdminProduct(db, key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return store.Product{}, errors.New("product not found")
	}
	return p, err
}

func productReceipt(domains publicDomains, p store.Product) mcpProductReceipt {
	return mcpProductReceipt{ID: p.ID, Slug: p.Slug, Name: p.Name, Published: p.Published, PageURL: domains.Primary + "/products/" + productPathKey(p)}
}

func variantOutput(v store.Variant) mcpVariantOutput {
	return mcpVariantOutput{
		ID: v.ID, ProductID: v.ProductID, Platform: v.Platform, Identifier: v.Identifier,
		DisplayName: v.DisplayName, Arch: v.Arch, InstallerType: v.InstallerType, MinOS: v.MinOS, Published: v.Published,
	}
}

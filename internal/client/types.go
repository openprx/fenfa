package client

import (
	"encoding/json"
	"time"
)

type apiEnvelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type HealthData struct {
	Status string `json:"status"`
}
type WhoAmIData struct {
	Scope      string   `json:"scope"`
	Scopes     []string `json:"scopes"`
	TokenID    string   `json:"token_id,omitempty"`
	Name       string   `json:"name,omitempty"`
	ProductIDs []string `json:"product_ids,omitempty"`
}

// AccessToken is a personal token; Token holds the plaintext only on creation.
type AccessToken struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	TokenPrefix string   `json:"token_prefix"`
	Token       string   `json:"token,omitempty"`
	Copyable    bool     `json:"copyable"`
	ProductIDs  []string `json:"product_ids"`
	Products    []struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"products"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AccessTokenInput omits a field (nil) to keep it; ProductIDs replaces all grants.
type AccessTokenInput struct {
	Name       *string   `json:"name,omitempty"`
	ProductIDs *[]string `json:"product_ids,omitempty"`
}
type UploadConfigData struct {
	StorageType  string `json:"storage_type"`
	UploadDomain string `json:"upload_domain,omitempty"`
}

type ProductSummary struct {
	ID              string     `json:"id"`
	Slug            string     `json:"slug"`
	Name            string     `json:"name"`
	Description     string     `json:"description,omitempty"`
	IconURL         string     `json:"icon_url,omitempty"`
	Published       bool       `json:"published"`
	VariantCount    int        `json:"variant_count,omitempty"`
	Platforms       []string   `json:"platforms,omitempty"`
	Downloads       int64      `json:"downloads,omitempty"`
	LatestVersion   string     `json:"latest_version,omitempty"`
	LatestBuild     int64      `json:"latest_build,omitempty"`
	LatestReleaseAt *time.Time `json:"latest_release_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type ProductListData struct {
	Items []ProductSummary `json:"items"`
	Total int64            `json:"total"`
}

type ProvisioningProfile struct {
	Name          string `json:"name,omitempty"`
	UUID          string `json:"uuid,omitempty"`
	TeamID        string `json:"team_id,omitempty"`
	TeamName      string `json:"team_name,omitempty"`
	ProfileType   string `json:"profile_type,omitempty"`
	CreationDate  string `json:"creation_date,omitempty"`
	ExpiryDate    string `json:"expiration_date,omitempty"`
	IsExpired     bool   `json:"is_expired,omitempty"`
	DeviceCount   int    `json:"device_count,omitempty"`
	AllDevices    bool   `json:"provisions_all_devices,omitempty"`
	BundleIDMatch string `json:"bundle_id,omitempty"`
}

type Release struct {
	ID                  string               `json:"id"`
	VariantID           string               `json:"variant_id,omitempty"`
	Version             string               `json:"version"`
	Build               int64                `json:"build"`
	CreatedAt           time.Time            `json:"created_at"`
	DownloadCount       int64                `json:"download_count"`
	SizeBytes           int64                `json:"size_bytes,omitempty"`
	Channel             string               `json:"channel,omitempty"`
	MinOS               string               `json:"min_os,omitempty"`
	Changelog           string               `json:"changelog,omitempty"`
	FileExt             string               `json:"file_ext,omitempty"`
	FileName            string               `json:"file_name,omitempty"`
	ProvisioningProfile *ProvisioningProfile `json:"provisioning_profile,omitempty"`
}

// ReleaseUpdateInput is a partial release update: nil fields are unchanged and "" clears a field.
type ReleaseUpdateInput struct {
	Changelog *string `json:"changelog,omitempty"`
	Channel   *string `json:"channel,omitempty"`
	MinOS     *string `json:"min_os,omitempty"`
}

type Variant struct {
	ID            string    `json:"id"`
	ProductID     string    `json:"product_id,omitempty"`
	ProductName   string    `json:"product_name,omitempty"`
	Platform      string    `json:"platform"`
	Identifier    string    `json:"identifier,omitempty"`
	LegacyAppID   *string   `json:"legacy_app_id,omitempty"`
	DisplayName   string    `json:"display_name,omitempty"`
	Arch          string    `json:"arch,omitempty"`
	InstallerType string    `json:"installer_type,omitempty"`
	MinOS         string    `json:"min_os,omitempty"`
	Published     bool      `json:"published"`
	SortOrder     int       `json:"sort_order"`
	Releases      []Release `json:"releases,omitempty"`
}

type ProductDetail struct {
	Product  ProductSummary `json:"product"`
	Variants []Variant      `json:"variants"`
}

type ProductCreateInput struct {
	Name        string  `json:"name,omitempty"`
	Slug        string  `json:"slug,omitempty"`
	Description *string `json:"description,omitempty"`
	Published   *bool   `json:"published,omitempty"`
}

type ProductUpdateInput = ProductCreateInput

type VariantInput struct {
	Platform      string `json:"platform,omitempty"`
	Identifier    string `json:"identifier,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	Arch          string `json:"arch,omitempty"`
	InstallerType string `json:"installer_type,omitempty"`
	MinOS         string `json:"min_os,omitempty"`
	Published     *bool  `json:"published,omitempty"`
	SortOrder     *int   `json:"sort_order,omitempty"`
}

type VariantStatsData struct {
	Product  ProductSummary `json:"product"`
	Variant  Variant        `json:"variant"`
	Releases []Release      `json:"releases"`
}

type UploadRequest struct {
	VariantID, FilePath, Version, Channel, MinOS, Changelog string
	Build                                                   int64
	Smart                                                   bool
	OnProgress                                              func(sent, total int64)
}

type UploadResult struct {
	App struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Platform  string `json:"platform"`
		BundleID  string `json:"bundle_id"`
		ProductID string `json:"product_id"`
		VariantID string `json:"variant_id"`
	} `json:"app"`
	Release struct {
		ID        string    `json:"id"`
		Version   string    `json:"version"`
		Build     int64     `json:"build"`
		CreatedAt time.Time `json:"created_at"`
	} `json:"release"`
	URLs struct {
		Page        string `json:"page"`
		ReleasePage string `json:"release_page"`
		Download    string `json:"download"`
		IOSManifest string `json:"ios_manifest,omitempty"`
		IOSInstall  string `json:"ios_install,omitempty"`
	} `json:"urls"`
}

type IOSDevice struct {
	ID                string     `json:"id"`
	UDID              string     `json:"udid"`
	DeviceName        string     `json:"device_name"`
	Model             string     `json:"model"`
	OSVersion         string     `json:"os_version"`
	CreatedAt         time.Time  `json:"created_at"`
	VerifiedAt        *time.Time `json:"verified_at,omitempty"`
	AppleRegistered   bool       `json:"apple_registered"`
	AppleRegisteredAt *time.Time `json:"apple_registered_at,omitempty"`
	AppleDeviceID     string     `json:"apple_device_id,omitempty"`
}
type IOSDeviceListData struct {
	Items []IOSDevice `json:"items"`
	Total int64       `json:"total"`
}
type AppleStatusData struct {
	Configured bool   `json:"configured"`
	Connected  bool   `json:"connected"`
	Message    string `json:"message"`
}
type BatchRegisterDeviceItem struct {
	DeviceID      string `json:"device_id"`
	Success       bool   `json:"success"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
	AppleDeviceID string `json:"apple_device_id,omitempty"`
}
type BatchRegisterResult struct {
	SuccessCount int                       `json:"success_count"`
	FailCount    int                       `json:"fail_count"`
	Results      []BatchRegisterDeviceItem `json:"results"`
}
type EventItem struct {
	Ts        time.Time `json:"ts"`
	Type      string    `json:"type"`
	AppID     string    `json:"app_id,omitempty"`
	VariantID string    `json:"variant_id,omitempty"`
	ReleaseID string    `json:"release_id,omitempty"`
	IP        string    `json:"ip,omitempty"`
	UA        string    `json:"ua,omitempty"`
	Extra     string    `json:"extra,omitempty"`
}
type EventListData struct {
	Items []EventItem `json:"items"`
	Total int64       `json:"total"`
}

type SystemSettings struct {
	PrimaryDomain      string   `json:"primary_domain"`
	SecondaryDomains   []string `json:"secondary_domains"`
	Organization       string   `json:"organization"`
	UpdatedAt          string   `json:"updated_at,omitempty"`
	StorageType        string   `json:"storage_type"`
	UploadDomain       string   `json:"upload_domain,omitempty"`
	S3Configured       bool     `json:"s3_configured"`
	S3AccessKeySet     bool     `json:"s3_access_key_set"`
	S3Endpoint         string   `json:"s3_endpoint,omitempty"`
	S3Bucket           string   `json:"s3_bucket,omitempty"`
	S3PublicURL        string   `json:"s3_public_url,omitempty"`
	AppleConfigured    bool     `json:"apple_configured"`
	ApplePrivateKeySet bool     `json:"apple_private_key_set"`
	AppleKeyID         string   `json:"apple_key_id,omitempty"`
	AppleIssuerID      string   `json:"apple_issuer_id,omitempty"`
	AppleTeamID        string   `json:"apple_team_id,omitempty"`
}

type SystemSettingsUpdate struct {
	PrimaryDomain    string   `json:"primary_domain"`
	SecondaryDomains []string `json:"secondary_domains"`
	Organization     string   `json:"organization"`
	StorageType      *string  `json:"storage_type,omitempty"`
	UploadDomain     *string  `json:"upload_domain,omitempty"`
	S3Endpoint       *string  `json:"s3_endpoint,omitempty"`
	S3Bucket         *string  `json:"s3_bucket,omitempty"`
	S3AccessKey      *string  `json:"s3_access_key,omitempty"`
	S3SecretKey      *string  `json:"s3_secret_key,omitempty"`
	S3PublicURL      *string  `json:"s3_public_url,omitempty"`
	AppleKeyID       string   `json:"apple_key_id,omitempty"`
	AppleIssuerID    string   `json:"apple_issuer_id,omitempty"`
	ApplePrivateKey  string   `json:"apple_private_key,omitempty"`
	AppleTeamID      string   `json:"apple_team_id,omitempty"`
}

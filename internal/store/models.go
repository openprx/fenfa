package store

import "time"

type Product struct {
	ID          string    `gorm:"primaryKey;size:64" json:"id"`
	Slug        string    `gorm:"uniqueIndex;size:128" json:"slug"`
	Name        string    `gorm:"size:255" json:"name"`
	Description string    `gorm:"type:text" json:"description"`
	IconPath    string    `gorm:"size:255" json:"icon_path"`
	Published   bool      `gorm:"default:true;index" json:"published"`
	LegacyAppID *string   `gorm:"uniqueIndex;size:64" json:"legacy_app_id,omitempty"`
	CreatedAt   time.Time `gorm:"index" json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// RetainReleases keeps only the newest N releases per variant; 0 keeps all.
	RetainReleases int `gorm:"default:0" json:"retain_releases"`
	// AccessMode gates the install page: "" or "public" (anyone with the link),
	// "password", or "link" (valid share links only). AccessVersion changes
	// with the mode or password so earlier password grants stop working.
	AccessMode    string `gorm:"size:16" json:"access_mode"`
	PasswordHash  string `gorm:"size:255" json:"-"`
	AccessVersion int64  `json:"-"`
}

// ShareLink opens a non-public install page until ExpiresAt. The token is kept
// so it can be copied again: it is a URL meant to be shared.
type ShareLink struct {
	ID        string    `gorm:"primaryKey;size:64" json:"id"`
	ProductID string    `gorm:"index;size:64" json:"product_id"`
	Token     string    `gorm:"uniqueIndex;size:64" json:"-"`
	Label     string    `gorm:"size:128" json:"label"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

// ServerKey is a random key the server creates on first use, such as the
// HMAC key that signs install-page access grants.
type ServerKey struct {
	Name  string `gorm:"primaryKey;size:64"`
	Value []byte
}

type Variant struct {
	ID            string    `gorm:"primaryKey;size:64" json:"id"`
	ProductID     string    `gorm:"index;index:idx_variants_prod_pub_sort,priority:1;size:64" json:"product_id"`
	Platform      string    `gorm:"index;index:idx_variants_plat_created,priority:1;size:16" json:"platform"`
	Identifier    string    `gorm:"index;size:255" json:"identifier"`
	DisplayName   string    `gorm:"size:255" json:"display_name"`
	Arch          string    `gorm:"size:32" json:"arch"`
	InstallerType string    `gorm:"size:32" json:"installer_type"`
	MinOS         string    `gorm:"size:64" json:"min_os"`
	Published     bool      `gorm:"default:true;index;index:idx_variants_prod_pub_sort,priority:2" json:"published"`
	SortOrder     int       `gorm:"default:0;index:idx_variants_prod_pub_sort,priority:3" json:"sort_order"`
	LegacyAppID   *string   `gorm:"uniqueIndex;size:64" json:"legacy_app_id,omitempty"`
	CreatedAt     time.Time `gorm:"index:idx_variants_prod_pub_sort,priority:4;index:idx_variants_plat_created,priority:2" json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type App struct {
	ID            string    `gorm:"primaryKey;size:64" json:"id"`
	Platform      string    `gorm:"index;size:16" json:"platform"`
	BundleID      string    `gorm:"index;size:255" json:"bundle_id"`
	ApplicationID string    `gorm:"index;size:255" json:"application_id"`
	Name          string    `gorm:"size:255" json:"name"`
	IconPath      string    `gorm:"size:255" json:"icon_path"`
	Published     bool      `gorm:"default:true;index" json:"published"`
	CreatedAt     time.Time `json:"created_at"`
}

type Release struct {
	ID            string    `gorm:"primaryKey;size:64" json:"id"`
	AppID         string    `gorm:"index;index:idx_releases_app_created,priority:1;size:64" json:"app_id"`
	VariantID     string    `gorm:"index;index:idx_releases_var_build_created,priority:1;size:64" json:"variant_id"`
	Version       string    `gorm:"size:64" json:"version"`
	Build         int64     `gorm:"index;index:idx_releases_var_build_created,priority:2,sort:desc" json:"build"`
	Changelog     string    `gorm:"type:text" json:"changelog"`
	MinOS         string    `gorm:"size:64" json:"min_os"`
	SizeBytes     int64     `json:"size_bytes"`
	SHA256        string    `gorm:"size:128" json:"sha256"`
	StoragePath   string    `gorm:"size:512" json:"storage_path"`
	FileName      string    `gorm:"size:255" json:"file_name"`
	FileExt       string    `gorm:"size:32" json:"file_ext"`
	MimeType      string    `gorm:"size:128" json:"mime_type"`
	Notarized     bool      `json:"notarized"`
	DownloadCount int64     `gorm:"index" json:"download_count"`
	Channel       string    `gorm:"size:64" json:"channel"`
	CreatedAt     time.Time `gorm:"index;index:idx_releases_var_build_created,priority:3,sort:desc;index:idx_releases_app_created,priority:2,sort:desc" json:"created_at"`
}

type AuthToken struct {
	Token     string     `gorm:"primaryKey;size:128"`
	Label     string     `gorm:"size:128"`
	Scopes    string     `gorm:"size:128"`
	RateLimit int        `gorm:"default:0"`
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at"`
}

// AccessToken is a personal credential bound to one person. Authentication
// uses the SHA-256 hash. With FENFA_SECRET_KEY set, the plaintext is also kept
// encrypted so admins can copy it again later.
type AccessToken struct {
	ID              string    `gorm:"primaryKey;size:64" json:"id"`
	Name            string    `gorm:"size:128" json:"name"`
	TokenHash       string    `gorm:"uniqueIndex;size:64" json:"-"`
	TokenPrefix     string    `gorm:"size:16" json:"token_prefix"`
	TokenCiphertext []byte    `json:"-"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// AccessTokenProduct grants an AccessToken full control of one product.
type AccessTokenProduct struct {
	TokenID   string `gorm:"primaryKey;size:64"`
	ProductID string `gorm:"primaryKey;size:64;index"`
}

type Event struct {
	ID        uint      `gorm:"primaryKey"`
	Ts        time.Time `gorm:"autoCreateTime;index:,sort:desc;index:idx_events_type_ts,priority:2,sort:desc;index:idx_events_var_ts,priority:2,sort:desc;index:idx_events_rel_ts,priority:2,sort:desc;index:idx_events_app_ts,priority:2,sort:desc"`
	Type      string    `gorm:"size:32;index:idx_events_type_ts,priority:1"`
	AppID     string    `gorm:"size:64;index:idx_events_app_ts,priority:1"`
	VariantID string    `gorm:"size:64;index;index:idx_events_var_ts,priority:1"`
	ReleaseID string    `gorm:"size:64;index:idx_events_rel_ts,priority:1"`
	IP        string    `gorm:"size:64"`
	UA        string    `gorm:"size:255"`
	Extra     string    `gorm:"type:text"`
}

type IOSDevice struct {
	ID                string     `gorm:"primaryKey;size:64"`
	UDID              string     `gorm:"column:ud_id;uniqueIndex;size:128"`
	DeviceName        string     `gorm:"size:128"`
	Model             string     `gorm:"size:128"`
	OSVersion         string     `gorm:"size:64"`
	CreatedAt         time.Time  `gorm:"index" json:"created_at"`
	VerifiedAt        *time.Time `json:"verified_at"`
	LastIP            string     `gorm:"size:64"`
	AppleRegistered   bool       `gorm:"default:false" json:"apple_registered"`
	AppleRegisteredAt *time.Time `json:"apple_registered_at"`
	AppleDeviceID     string     `gorm:"size:64" json:"apple_device_id"`
}

type DeviceAppBinding struct {
	ID        string    `gorm:"primaryKey;size:64"`
	DeviceID  string    `gorm:"index;size:64" json:"device_id"`
	UDID      string    `gorm:"index;index:idx_bindings_var_udid,priority:2;size:128" json:"udid"`
	AppID     string    `gorm:"index;size:64" json:"app_id"`
	VariantID string    `gorm:"index;index:idx_bindings_var_udid,priority:1;size:64" json:"variant_id"`
	CreatedAt time.Time `json:"created_at"`
}

type SystemSettings struct {
	ID               string    `gorm:"primaryKey;size:64" json:"id"`
	PrimaryDomain    string    `gorm:"size:255" json:"primary_domain"`
	SecondaryDomains string    `gorm:"type:text" json:"secondary_domains"`
	Organization     string    `gorm:"size:255" json:"organization"`
	UpdatedAt        time.Time `json:"updated_at"`
	StorageType      string    `gorm:"size:32;default:local" json:"storage_type"`
	UploadDomain     string    `gorm:"size:255" json:"upload_domain"`
	S3Endpoint       string    `gorm:"size:255" json:"-"`
	S3Bucket         string    `gorm:"size:255" json:"-"`
	S3AccessKey      string    `gorm:"size:255" json:"-"`
	S3SecretKey      string    `gorm:"size:512" json:"-"`
	S3PublicURL      string    `gorm:"size:255" json:"s3_public_url"`
	AppleKeyID       string    `gorm:"size:64" json:"-"`
	AppleIssuerID    string    `gorm:"size:64" json:"-"`
	ApplePrivateKey  string    `gorm:"type:text" json:"-"`
	AppleTeamID      string    `gorm:"size:32" json:"-"`
	// Scheduled database backups to the S3 bucket above. LastBackupAt is the
	// last success; LastBackupError is the result of the last attempt.
	BackupEnabled       bool       `gorm:"default:false" json:"backup_enabled"`
	BackupIntervalHours int        `gorm:"default:24" json:"backup_interval_hours"`
	BackupKeep          int        `gorm:"default:7" json:"backup_keep"`
	LastBackupAt        *time.Time `json:"last_backup_at"`
	LastBackupKey       string     `gorm:"size:255" json:"last_backup_key"`
	LastBackupError     string     `gorm:"type:text" json:"last_backup_error"`
}

type UDIDNonce struct {
	Nonce            string    `gorm:"primaryKey;size:64"`
	AppID            string    `gorm:"size:64;index"`
	VariantID        string    `gorm:"size:64;index" json:"variant_id"`
	ReleaseID        string    `gorm:"size:64" json:"-"`
	DeviceID         string    `gorm:"size:64;index" json:"-"`
	BrowserTokenHash string    `gorm:"size:64;index;index:idx_nonces_token_used,priority:1" json:"-"`
	CreatedAt        time.Time `gorm:"index:idx_nonces_token_used,priority:3,sort:desc" json:"created_at"`
	ExpiresAt        time.Time `gorm:"index" json:"expires_at"`
	Used             bool      `gorm:"default:false;index;index:idx_nonces_token_used,priority:2" json:"used"`
}

type ProvisioningProfile struct {
	ID                   string    `gorm:"primaryKey;size:64" json:"id"`
	ReleaseID            string    `gorm:"uniqueIndex;size:64" json:"release_id"`
	UUID                 string    `gorm:"size:64;index" json:"uuid"`
	Name                 string    `gorm:"size:255" json:"name"`
	TeamID               string    `gorm:"size:32;index" json:"team_id"`
	TeamName             string    `gorm:"size:255" json:"team_name"`
	AppIDName            string    `gorm:"size:255" json:"app_id_name"`
	AppIDPrefix          string    `gorm:"size:32" json:"app_id_prefix"`
	BundleID             string    `gorm:"size:255;index" json:"bundle_id"`
	Platform             string    `gorm:"size:32" json:"platform"`
	ProfileType          string    `gorm:"size:32" json:"profile_type"`
	ProvisionsAllDevices bool      `json:"provisions_all_devices"`
	CreationDate         time.Time `json:"creation_date"`
	ExpirationDate       time.Time `gorm:"index" json:"expiration_date"`
	Certificates         string    `gorm:"type:text" json:"certificates"`
	ProvisionedDevices   string    `gorm:"type:text" json:"provisioned_devices"`
	Entitlements         string    `gorm:"type:text" json:"entitlements"`
	CreatedAt            time.Time `json:"created_at"`
}

// SigningPolicy turns on server-side signing for one variant. Identifier is
// the bundle ID or package name the admin allows Fenfa to sign for it.
type SigningPolicy struct {
	VariantID  string    `gorm:"primaryKey;size:64" json:"variant_id"`
	Identifier string    `gorm:"size:255" json:"identifier"`
	KeyAlias   string    `gorm:"size:255" json:"key_alias"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ProductWebhook announces a product's new releases to a DingTalk bot or a
// generic JSON endpoint. URL and Secret are credentials and are never
// returned by the API. Releases created after NotifiedAt are not announced yet.
type ProductWebhook struct {
	ProductID  string `gorm:"primaryKey;size:64"`
	Kind       string `gorm:"size:16"` // "dingtalk" or "json"
	URL        string `gorm:"type:text"`
	Secret     string `gorm:"size:512"`
	NotifiedAt time.Time
	UpdatedAt  time.Time
}

// SigningSecret is one AES-256-GCM sealed signing file. Scope is "team" for
// Apple identities shared by every variant, or a variant ID.
type SigningSecret struct {
	Scope      string    `gorm:"primaryKey;size:64" json:"scope"`
	Name       string    `gorm:"primaryKey;size:255" json:"name"`
	Ciphertext []byte    `json:"-"`
	UpdatedAt  time.Time `json:"updated_at"`
}

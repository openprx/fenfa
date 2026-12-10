export type Platform = 'ios' | 'android' | 'macos' | 'windows' | 'linux'
export interface ProvisioningProfile {
  uuid: string; name: string; team_id: string; team_name: string; bundle_id: string; profile_type: string
  provisions_all_devices: boolean; creation_date: string; expiration_date: string
  provisioned_devices?: string[]; device_count?: number
}
export interface AdminRelease {
  id: string; version: string; build?: number; created_at: string; download_count?: number; size_bytes?: number
  channel?: string; min_os?: string; changelog?: string; file_ext?: string; file_name?: string; provisioning_profile?: ProvisioningProfile
  variant_id?: string
}
/** Partial release update: omitted fields are unchanged, '' clears a field. */
export interface ReleaseUpdateInput { changelog?: string; channel?: string; min_os?: string }
export interface AdminVariant {
  id: string; product_id?: string; platform: Platform; identifier: string; display_name?: string
  arch?: string; installer_type?: string; min_os?: string; published: boolean; sort_order?: number; releases: AdminRelease[]
}
export interface AdminProduct {
  id: string; slug: string; name: string; description?: string; icon_url?: string; published: boolean
  retain_releases?: number; created_at?: string; updated_at?: string; access_mode?: AccessMode; password_set?: boolean
}
export type AccessMode = 'public' | 'password' | 'link'
export interface ShareLink { id: string; label: string; expires_at: string; created_at: string; expired: boolean; url: string }
export interface ProductSummary extends AdminProduct {
  variant_count: number; platforms: Platform[]; downloads: number
  latest_version?: string; latest_build?: number; latest_release_at?: string
}
export interface ProductDetail { product: AdminProduct; variants: AdminVariant[]; usage?: { size_bytes: number; release_count: number } }
export interface IOSDevice {
  id: string; udid: string; device_name: string; model: string; os_version: string; created_at: string
  verified_at?: string; apple_registered: boolean; apple_registered_at?: string; apple_device_id?: string
}
export interface IOSVariantOption { id: string; identifier: string; display_name: string; product_id: string; product_name: string }
export interface VariantOption extends IOSVariantOption { platform: Platform; arch?: string; installer_type?: string }
export interface EventItem { ts: string; type: string; app_id: string; variant_id: string; release_id: string; ip: string; ua: string; extra: string }
export interface SystemSettings {
  primary_domain: string; secondary_domains: string[]; organization: string; updated_at: string; storage_type: string
  upload_domain?: string; s3_configured: boolean; s3_access_key_set: boolean; s3_endpoint?: string
  s3_bucket?: string; s3_public_url?: string; apple_configured: boolean; apple_private_key_set: boolean
  apple_key_id?: string; apple_issuer_id?: string; apple_team_id?: string
  backup_enabled: boolean; backup_interval_hours: number; backup_keep: number
  last_backup_at?: string; last_backup_key?: string; last_backup_error?: string
}
export interface BackupResult { key: string; size_bytes: number; created_at: string; deleted: number }
export interface BatchRegisterResult { device_id: string; success: boolean; message?: string; error?: string; apple_device_id?: string }
export type WebhookKind = 'dingtalk' | 'json'
/** A stored signing file or password; contents are never returned. Scope is 'team' or a variant ID. */
export interface SigningSecret { scope: string; name: string; updated_at: string }
export interface SigningPolicy { variant_id: string; identifier: string; key_alias: string; updated_at: string }
export interface VariantSigning { enabled: boolean; policy: SigningPolicy | null }
export interface ProductWebhook { configured: boolean; kind?: WebhookKind; host?: string; secret_set: boolean }
export interface WhoAmI { scope: 'admin' | 'member'; scopes: string[]; token_id?: string; name?: string; product_ids?: string[] }
export interface AccessToken {
  id: string; name: string; token_prefix: string; product_ids: string[]; products: Array<{ id: string; slug: string; name: string }>
  copyable: boolean; created_at: string; updated_at: string; token?: string
}

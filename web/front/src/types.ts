export type Platform = 'ios' | 'android' | 'macos' | 'windows' | 'linux'
export type SheetKind = '' | 'history' | 'platforms' | 'share'
export interface ReleaseActions { download?: string; release_page?: string; ios_manifest?: string; ios_install?: string }
export interface ProvisioningProfile {
  uuid: string; name: string; team_name: string; bundle_id: string; platform: string; profile_type: string
  provisions_all_devices: boolean; creation_date: string; expiration_date: string
  provisioned_devices?: string[]; device_count?: number
}
export interface ReleaseItem {
  id: string; version: string; build?: number; created_at: string; download_count?: number; size_bytes?: number
  channel?: string; min_os?: string; changelog?: string; notarized?: boolean; lan_cache?: boolean
  actions: ReleaseActions; provisioning_profile?: ProvisioningProfile
}
export interface VariantItem {
  id: string; platform: Platform; identifier: string; display_name?: string; arch?: string; installer_type?: string
  min_os?: string; published?: boolean; latest_release?: ReleaseItem | null; releases: ReleaseItem[]
}
export interface ProductInfo { id: string; slug?: string; name: string; description?: string; icon_url?: string; published?: boolean }
export interface ProductPayload { product: ProductInfo; variants: VariantItem[] }
export interface UdidStatus { bound: boolean; eligibility: 'eligible' | 'unavailable' | 'unknown' }
export type AccessMode = 'public' | 'password' | 'link'

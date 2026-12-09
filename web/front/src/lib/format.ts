import type { Platform, ProvisioningProfile, ReleaseItem } from '../types'
import { archLabel } from './platform'

const PLATFORM_LABELS: Record<Platform, string> = {
  ios: 'iOS',
  android: 'Android',
  macos: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
}

export function platformLabel(platform: Platform | string): string {
  return PLATFORM_LABELS[platform as Platform] || platform
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return ''
  const units = ['B', 'KB', 'MB', 'GB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  const digits = value >= 100 || unit === 0 ? 0 : 1
  return `${value.toFixed(digits)} ${units[unit]}`
}

export function formatDate(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${month}-${day}`
}

export function formatReleaseTime(value?: string): string {
  if (!value) return ''
  const day = formatDate(value)
  if (!day) return ''
  const date = new Date(value)
  const hour = String(date.getHours()).padStart(2, '0')
  const minute = String(date.getMinutes()).padStart(2, '0')
  return `${day} ${hour}:${minute}`
}

export function formatFullDate(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

export function isProfileExpired(profile?: ProvisioningProfile): boolean {
  if (!profile?.expiration_date) return false
  const expires = new Date(profile.expiration_date).getTime()
  return Number.isFinite(expires) && expires < Date.now()
}

export function isReleaseExpired(release?: ReleaseItem | null): boolean {
  return Boolean(release && isProfileExpired(release.provisioning_profile))
}

export function releaseSize(release?: ReleaseItem | null): string {
  return formatBytes(release?.size_bytes)
}

export function releaseMeta(release?: ReleaseItem | null): string {
  if (!release) return ''
  const parts = [release.version ? `${release.version}` : '']
  if (release.build) parts.push(`Build ${release.build}`)
  const size = releaseSize(release)
  if (size) parts.push(size)
  return parts.filter(Boolean).join(' · ')
}

export function changelogLines(changelog?: string): string[] {
  if (!changelog) return []
  return changelog
    .split(/\r?\n/)
    .map((line) => line.replace(/^\s*[-*•]\s*/, '').trim())
    .filter(Boolean)
}

export function firstLine(changelog?: string): string {
  return changelogLines(changelog)[0] || ''
}

export function cleanMinOS(value?: string): string {
  return (value || '').replace(/\.0$/, '')
}

export function requirementsLabel(
  platform: Platform,
  variantMinOS?: string,
  releaseMinOS?: string,
  profile?: ProvisioningProfile,
  arch?: string,
): string {
  const minOS = cleanMinOS(releaseMinOS || variantMinOS)
  switch (platform) {
    case 'ios': {
      const suffix = profile?.profile_type === 'ad-hoc' ? 'Ad-Hoc' : profile?.provisions_all_devices ? '企业签名' : ''
      return [minOS ? `iOS ${minOS} 或更新` : '需要 iOS', suffix].filter(Boolean).join(' · ')
    }
    case 'android':
      return [minOS ? `Android ${minOS} 或更新` : '需要 Android', archLabel(arch)].filter(Boolean).join(' · ')
    case 'macos':
      return minOS ? `macOS ${minOS} 或更新` : '需要 macOS'
    case 'windows':
      return [minOS ? `Windows ${minOS} 或更新` : '需要 Windows', '已签名'].filter(Boolean).join(' · ')
    case 'linux':
      return minOS ? `Linux ${minOS} 或更新` : 'Debian / Ubuntu 与通用包'
  }
}

export function joinClasses(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(' ')
}

export function extLabel(variant: { installer_type?: string }, release?: ReleaseItem | null): string {
  const ext = (variant.installer_type || release?.actions?.download || '').toLowerCase()
  if (ext.includes('appimage')) return '.AppImage'
  if (ext.includes('tar.gz')) return '.tar.gz'
  for (const candidate of ['.dmg', '.pkg', '.msi', '.exe', '.deb', '.rpm', '.apk', '.ipa', '.zip']) {
    if (ext.includes(candidate)) return candidate
  }
  return variant.installer_type ? `.${variant.installer_type}` : ''
}

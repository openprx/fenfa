import type { Platform, ProvisioningProfile } from '../types'

export const PLATFORM_NAMES: Record<Platform, string> = {
  ios: 'iOS',
  android: 'Android',
  macos: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
}

export function platformLabel(platform: string): string {
  return PLATFORM_NAMES[platform as Platform] || platform
}

export function joinClasses(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(' ')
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
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

export function formatShortDate(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return `${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`
}

export function formatDateTime(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return `${formatDate(value)} ${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`
}

export function relativeDate(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  const now = new Date()
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
  const day = new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
  const diff = startOfToday - day
  const days = Math.round(diff / 86400000)
  if (days <= 0) return '今天'
  if (days === 1) return '昨天'
  if (days < 7) return `${days} 天前`
  return formatShortDate(value)
}

export function isProfileExpired(profile?: ProvisioningProfile): boolean {
  if (!profile?.expiration_date) return false
  const expires = new Date(profile.expiration_date).getTime()
  return Number.isFinite(expires) && expires < Date.now()
}

export function firstLine(value?: string): string {
  if (!value) return ''
  const line = value
    .split(/\r?\n/)
    .map((item) => item.replace(/^\s*[-*•]\s*/, '').trim())
    .find(Boolean)
  return line || ''
}

export function slugify(value: string): string {
  return value
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
}

const GLYPH_COLORS = ['#3895ff', '#3dd68c', '#ff8a3d', '#c792ff', '#d6d9e0', '#ffb84d']

export function glyphColor(value: string): string {
  let hash = 0
  for (let index = 0; index < value.length; index += 1) {
    hash = (hash * 31 + value.charCodeAt(index)) >>> 0
  }
  return GLYPH_COLORS[hash % GLYPH_COLORS.length]
}

export function eventTypeLabel(type: string): string {
  const labels: Record<string, string> = {
    visit: '访问',
    click: '点击',
    download: '下载',
    install: '安装',
    bind: '登记',
    upload: '上传',
  }
  return labels[type] || type
}

export function releaseLabel(version?: string, build?: number): string {
  if (!version) return ''
  return build ? `${version} · Build ${build}` : version
}

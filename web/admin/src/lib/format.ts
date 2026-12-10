import type { Platform, ProvisioningProfile } from '../types'

const PLATFORMS: Record<Platform, string> = { ios: 'iOS', android: 'Android', macos: 'macOS', windows: 'Windows', linux: 'Linux' }
const EVENTS: Record<string, string> = { visit: '访问', click: '点击', download: '下载', install: '安装', bind: '登记', upload: '上传', resign: '重签', resign_failed: '重签失败' }
const GLYPHS = ['#3895ff', '#3dd68c', '#ff8a3d', '#c792ff', '#d6d9e0', '#ffb84d']
const pad = (n: number) => String(n).padStart(2, '0')
const parseDate = (v?: string) => { if (!v) return null; const d = new Date(v); return Number.isNaN(d.getTime()) ? null : d }

export const platformLabel = (p: string) => PLATFORMS[p as Platform] || p
export const eventTypeLabel = (t: string) => EVENTS[t] || t
export const joinClasses = (...parts: Array<string | false | null | undefined>) => parts.filter(Boolean).join(' ')
export const slugify = (v: string) => v.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '')
export const firstLine = (v?: string) => v?.split(/\r?\n/).map((s) => s.replace(/^\s*[-*•]\s*/, '').trim()).find(Boolean) || ''
export const releaseLabel = (v?: string, b?: number) => (!v ? '' : b ? `${v} · Build ${b}` : v)
export const formatShortDate = (v?: string) => { const d = parseDate(v); return d ? `${pad(d.getMonth() + 1)}-${pad(d.getDate())}` : '' }
export const formatDateTime = (v?: string) => { const d = parseDate(v); return d ? `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}` : '' }
export const isProfileExpired = (p?: ProvisioningProfile) => { if (!p?.expiration_date) return false; const t = new Date(p.expiration_date).getTime(); return Number.isFinite(t) && t < Date.now() }

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return ''
  const units = ['B', 'KB', 'MB', 'GB']
  let v = bytes, u = 0
  while (v >= 1024 && u < 3) { v /= 1024; u++ }
  return `${v.toFixed(v >= 100 || u === 0 ? 0 : 1)} ${units[u]}`
}

export function relativeDate(v?: string): string {
  const d = parseDate(v)
  if (!d) return ''
  const now = new Date()
  const days = Math.round((new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime() - new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()) / 86400000)
  return days <= 0 ? '今天' : days === 1 ? '昨天' : days < 7 ? `${days} 天前` : formatShortDate(v)
}

export function glyphColor(v: string): string {
  let h = 0
  for (let i = 0; i < v.length; i++) h = (h * 31 + v.charCodeAt(i)) >>> 0
  return GLYPHS[h % GLYPHS.length]
}

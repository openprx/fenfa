import type { Platform, ProvisioningProfile, ReleaseItem } from '../types'
import { archLabel } from './platform'

const PLATFORMS: Record<Platform, string> = { ios: 'iOS', android: 'Android', macos: 'macOS', windows: 'Windows', linux: 'Linux' }
const pad = (n: number) => String(n).padStart(2, '0')
const parseDate = (v?: string) => { if (!v) return null; const d = new Date(v); return Number.isNaN(d.getTime()) ? null : d }

export const platformLabel = (p: Platform | string) => PLATFORMS[p as Platform] || p
export const joinClasses = (...parts: Array<string | false | null | undefined>) => parts.filter(Boolean).join(' ')
export const cleanMinOS = (v?: string) => (v || '').replace(/\.0$/, '')
export const formatDate = (v?: string) => { const d = parseDate(v); return d ? `${pad(d.getMonth() + 1)}-${pad(d.getDate())}` : '' }
export const formatReleaseTime = (v?: string) => { const d = parseDate(v); return d ? `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}` : '' }
export const isProfileExpired = (p?: ProvisioningProfile) => { if (!p?.expiration_date) return false; const t = new Date(p.expiration_date).getTime(); return Number.isFinite(t) && t < Date.now() }

export function releaseSize(r?: ReleaseItem | null): string {
  const b = r?.size_bytes
  if (!b || b <= 0) return ''
  const units = ['B', 'KB', 'MB', 'GB']
  let v = b, u = 0
  while (v >= 1024 && u < 3) { v /= 1024; u++ }
  return `${v.toFixed(v >= 100 || u === 0 ? 0 : 1)} ${units[u]}`
}

// One platform's own version, e.g. "0.2.0 (68)": platforms can sit on different builds.
export const releaseLabel = (r?: ReleaseItem | null) =>
  r?.version ? (r.build ? `${r.version} (${r.build})` : r.version) : ''

export const releaseMeta = (r?: ReleaseItem | null) =>
  r ? [r.version || '', r.build ? `Build ${r.build}` : '', releaseSize(r)].filter(Boolean).join(' · ') : ''

export const changelogLines = (c?: string) =>
  c ? c.split(/\r?\n/).map((l) => l.replace(/^\s*[-*•]\s*/, '').trim()).filter(Boolean) : []

export const firstLine = (c?: string) => changelogLines(c)[0] || ''

export function requirementsLabel(p: Platform, vMin?: string, rMin?: string, prof?: ProvisioningProfile, arch?: string): string {
  const m = cleanMinOS(rMin || vMin)
  if (p === 'ios') return [m ? `iOS ${m} 或更新` : '需要 iOS', prof?.profile_type === 'ad-hoc' ? 'Ad-Hoc' : prof?.provisions_all_devices ? '企业签名' : ''].filter(Boolean).join(' · ')
  if (p === 'android') return [m ? `Android ${m} 或更新` : '需要 Android', archLabel(arch)].filter(Boolean).join(' · ')
  if (p === 'macos') return m ? `macOS ${m} 或更新` : '需要 macOS'
  if (p === 'windows') return [m ? `Windows ${m} 或更新` : '需要 Windows', '已签名'].filter(Boolean).join(' · ')
  return m ? `Linux ${m} 或更新` : 'Debian / Ubuntu 与通用包'
}

export function extLabel(v: { installer_type?: string }, r?: ReleaseItem | null): string {
  const ext = (v.installer_type || r?.actions?.download || '').toLowerCase()
  if (ext.includes('appimage')) return '.AppImage'
  if (ext.includes('tar.gz')) return '.tar.gz'
  return ['.dmg', '.pkg', '.msi', '.exe', '.deb', '.rpm', '.apk', '.ipa', '.zip'].find((c) => ext.includes(c)) || (v.installer_type ? `.${v.installer_type}` : '')
}

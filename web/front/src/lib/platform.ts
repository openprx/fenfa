import type { Platform, VariantItem } from '../types'

export type Arch = 'arm64' | 'x64' | 'x86' | 'unknown'
export interface ClientInfo { platform: Platform | ''; arch: Arch; mobile: boolean; ios: boolean; ipad: boolean; android: boolean; inAppBrowser: string }
interface NavUA extends Navigator { userAgentData?: { mobile?: boolean; getHighEntropyValues?: (h: string[]) => Promise<{ architecture?: string; bitness?: string }> } }

const IN_APP: Array<[RegExp, string]> = [[/micromessenger/i, 'wechat'], [/feishu|lark/i, 'feishu'], [/dingtalk/i, 'dingtalk'], [/qq\//i, 'qq']]
const ARCH_LABELS: Record<string, string> = { arm64: 'ARM64', 'arm64-v8a': 'ARM64', aarch64: 'ARM64', x64: 'x64', x86_64: 'x64', x86: 'x86', intel: 'Intel', amd64: 'x64', universal: '通用' }

function detectInAppBrowser(): string {
  const forced = new URLSearchParams(window.location.search).get('inapp')
  if (forced && ['wechat', 'feishu', 'dingtalk', 'qq'].includes(forced)) return forced
  return IN_APP.find(([re]) => re.test(navigator.userAgent))?.[1] || ''
}

export function detectClient(): ClientInfo {
  const ua = navigator.userAgent, nav = navigator as NavUA
  const iphone = /iphone|ipod/i.test(ua), android = /android/i.test(ua)
  const ipad = /\bipad\b/i.test(ua) || (!iphone && !android && (navigator.maxTouchPoints || 0) > 1 && (/macintosh/i.test(ua) || nav.platform === 'MacIntel'))
  const ios = iphone || ipad
  const platform: Platform | '' = ios ? 'ios' : android ? 'android' : /windows/i.test(ua) ? 'windows' : /macintosh|mac os x/i.test(ua) ? 'macos' : /linux/i.test(ua) ? 'linux' : ''
  const low = ua.toLowerCase()
  const arch: Arch = ios || /arm64|aarch64|armv8/.test(low) ? 'arm64'
    : /x86_64|x64|win64|amd64|wow64/.test(low) ? 'x64'
    : /i686|i386|x86/.test(low) ? 'x86'
    : android || /macintosh|mac os x/i.test(ua) ? 'arm64'
    : /windows|linux/i.test(ua) ? 'x64' : 'unknown'
  return { platform, arch, mobile: ios || android || nav.userAgentData?.mobile === true || /mobile/i.test(ua), ios, ipad, android, inAppBrowser: detectInAppBrowser() }
}

export async function refineClientArch(client: ClientInfo): Promise<ClientInfo> {
  const get = (navigator as NavUA).userAgentData?.getHighEntropyValues
  if (!get) return client
  try {
    const v = await get(['architecture', 'bitness'])
    const a = (v.architecture || '').toLowerCase()
    const arch: Arch = a === 'arm' ? 'arm64' : a === 'x86' ? (v.bitness === '64' ? 'x64' : 'x86') : client.arch
    return arch === client.arch ? client : { ...client, arch }
  } catch { return client }
}

export const archLabel = (arch?: string) => (arch ? ARCH_LABELS[arch.toLowerCase()] || arch : '')
export const isAppleSiliconArch = (a?: string) => ['arm64', 'aarch64', 'apple-silicon'].includes((a || '').toLowerCase())
export const isIntelArch = (a?: string) => ['x64', 'x86_64', 'intel', 'amd64', 'x86'].includes((a || '').toLowerCase())

export function pickVariant(variants: VariantItem[], platform: Platform, arch: Arch): VariantItem | null {
  const cs = variants.filter((v) => v.platform === platform)
  if (!cs.length) return null
  if (platform === 'ios' || platform === 'android') return cs.find((v) => variantMatchesArch(v, arch)) || cs[0]
  if (platform === 'macos') return cs.find((v) => (arch !== 'x64' ? isAppleSiliconArch(v.arch) : isIntelArch(v.arch))) || cs[0]
  if (platform === 'windows') return cs.find((v) => (arch === 'arm64' ? isAppleSiliconArch(v.arch) : !isAppleSiliconArch(v.arch))) || cs[0]
  return cs.find((v) => !isAppleSiliconArch(v.arch)) || cs[0]
}

export function variantMatchesArch(v: VariantItem, arch: Arch): boolean {
  if (!v.arch) return true
  if (arch === 'arm64') return isAppleSiliconArch(v.arch) || /armeabi|armv7|arm/.test(v.arch.toLowerCase())
  if (arch === 'x64') return isIntelArch(v.arch)
  return arch === 'x86' && /x86(?!_64)/.test(v.arch.toLowerCase())
}

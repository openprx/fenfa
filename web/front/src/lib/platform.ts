import type { Platform, VariantItem } from '../types'

export type Arch = 'arm64' | 'x64' | 'x86' | 'unknown'

export interface ClientInfo {
  platform: Platform | ''
  arch: Arch
  mobile: boolean
  ios: boolean
  ipad: boolean
  android: boolean
  inAppBrowser: string
}

interface UADataValues {
  architecture?: string
  bitness?: string
  mobile?: boolean
  platform?: string
  model?: string
}

interface NavigatorWithUAData extends Navigator {
  userAgentData?: {
    mobile?: boolean
    platform?: string
    getHighEntropyValues?: (hints: string[]) => Promise<UADataValues>
  }
}

const IN_APP_BROWSERS: Array<[RegExp, string]> = [
  [/micromessenger/i, 'wechat'],
  [/feishu|lark/i, 'feishu'],
  [/dingtalk/i, 'dingtalk'],
  [/qq\//i, 'qq'],
]

export function detectInAppBrowser(): string {
  const forced = new URLSearchParams(window.location.search).get('inapp')
  if (forced && ['wechat', 'feishu', 'dingtalk', 'qq'].includes(forced)) return forced
  const ua = navigator.userAgent
  for (const [pattern, name] of IN_APP_BROWSERS) {
    if (pattern.test(ua)) return name
  }
  return ''
}

export function detectClient(): ClientInfo {
  const ua = navigator.userAgent
  const nav = navigator as NavigatorWithUAData
  const maxTouchPoints = navigator.maxTouchPoints || 0
  const inAppBrowser = detectInAppBrowser()

  // iPadOS 13+ can report the desktop Safari UA and `MacIntel` platform.
  // Touch capability is the reliable discriminator from a real Mac.
  const iphoneOrIPod = /iphone|ipod/i.test(ua)
  const android = /android/i.test(ua)
  const ipad = /\bipad\b/i.test(ua) ||
    (!iphoneOrIPod && !android && maxTouchPoints > 1 && (/macintosh/i.test(ua) || nav.platform === 'MacIntel'))
  const ios = iphoneOrIPod || ipad
  const mobile = ios || android || nav.userAgentData?.mobile === true || /mobile/i.test(ua)

  let platform: Platform | '' = ''
  if (ios) platform = 'ios'
  else if (android) platform = 'android'
  else if (/windows/i.test(ua)) platform = 'windows'
  else if (/macintosh|mac os x/i.test(ua)) platform = 'macos'
  else if (/linux/i.test(ua)) platform = 'linux'

  return {
    platform,
    arch: detectArch(ua, ios, android),
    mobile,
    ios,
    ipad,
    android,
    inAppBrowser,
  }
}

function detectArch(ua: string, ios: boolean, android: boolean): Arch {
  const lower = ua.toLowerCase()
  if (ios) return 'arm64'
  if (/arm64|aarch64|armv8/.test(lower)) return 'arm64'
  if (/x86_64|x64|win64|amd64|wow64/.test(lower)) return 'x64'
  if (/i686|i386|x86/.test(lower)) return 'x86'
  if (android) return 'arm64'
  if (/macintosh|mac os x/i.test(ua)) return 'arm64'
  if (/windows/i.test(ua)) return 'x64'
  if (/linux/i.test(ua)) return 'x64'
  return 'unknown'
}

// Chromium exposes the real CPU architecture through Client Hints. Safari and
// Firefox do not, so the UA heuristics above remain the fallback.
export async function refineClientArch(client: ClientInfo): Promise<ClientInfo> {
  const nav = navigator as NavigatorWithUAData
  if (!nav.userAgentData?.getHighEntropyValues) return client
  try {
    const values = await nav.userAgentData.getHighEntropyValues(['architecture', 'bitness'])
    const architecture = (values.architecture || '').toLowerCase()
    let arch: Arch = client.arch
    if (architecture === 'arm') arch = 'arm64'
    else if (architecture === 'x86') arch = values.bitness === '64' ? 'x64' : 'x86'
    if (arch === client.arch) return client
    return { ...client, arch }
  } catch {
    return client
  }
}

const ARCH_LABELS: Record<string, string> = {
  arm64: 'ARM64',
  'arm64-v8a': 'ARM64',
  aarch64: 'ARM64',
  x64: 'x64',
  x86_64: 'x64',
  x86: 'x86',
  intel: 'Intel',
  amd64: 'x64',
  universal: '通用',
}

export function archLabel(arch?: string): string {
  if (!arch) return ''
  return ARCH_LABELS[arch.toLowerCase()] || arch
}

export function isAppleSiliconArch(arch?: string): boolean {
  const value = (arch || '').toLowerCase()
  return value === 'arm64' || value === 'aarch64' || value === 'apple-silicon'
}

export function isIntelArch(arch?: string): boolean {
  const value = (arch || '').toLowerCase()
  return value === 'x64' || value === 'x86_64' || value === 'intel' || value === 'amd64' || value === 'x86'
}

// Returns the variant that best matches the detected platform/architecture.
export function pickVariant(variants: VariantItem[], platform: Platform, arch: Arch): VariantItem | null {
  const candidates = variants.filter((variant) => variant.platform === platform)
  if (candidates.length === 0) return null
  if (platform === 'ios' || platform === 'android') {
    if (candidates.length === 1) return candidates[0]
    const match = candidates.find((variant) => variantMatchesArch(variant, arch))
    return match || candidates[0]
  }
  if (platform === 'macos') {
    const wantArm = arch !== 'x64'
    return candidates.find((variant) => (wantArm ? isAppleSiliconArch(variant.arch) : isIntelArch(variant.arch))) || candidates[0]
  }
  if (platform === 'windows') {
    const wantArm = arch === 'arm64'
    return candidates.find((variant) => (wantArm ? isAppleSiliconArch(variant.arch) : !isAppleSiliconArch(variant.arch))) || candidates[0]
  }
  return candidates.find((variant) => !isAppleSiliconArch(variant.arch)) || candidates[0]
}

export function variantMatchesArch(variant: VariantItem, arch: Arch): boolean {
  if (!variant.arch) return true
  if (arch === 'arm64') return isAppleSiliconArch(variant.arch) || /armeabi|armv7|arm/.test(variant.arch.toLowerCase())
  if (arch === 'x64') return isIntelArch(variant.arch)
  if (arch === 'x86') return /x86(?!_64)/.test(variant.arch.toLowerCase())
  return false
}

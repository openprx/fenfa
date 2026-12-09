import { useEffect, useMemo, useState } from 'react'
import { AppIcon } from './AppIcon'
import { useQrCode } from '../hooks/useQrCode'
import { copyText, postEvent } from '../lib/api'
import type { ClientInfo } from '../lib/platform'
import { archLabel, isAppleSiliconArch, isIntelArch, pickVariant, variantMatchesArch } from '../lib/platform'
import {
  changelogLines,
  extLabel,
  formatReleaseTime,
  isProfileExpired,
  joinClasses,
  releaseSize,
  requirementsLabel,
} from '../lib/format'
import type { Platform, ProductPayload, ReleaseItem, VariantItem } from '../types'

interface DesktopPageProps {
  data: ProductPayload
  client: ClientInfo
  releaseParam: string
}

const DESKTOP_PLATFORMS: Platform[] = ['macos', 'windows', 'linux']
const PLATFORM_NAMES: Record<string, string> = {
  macos: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
  ios: 'iOS',
  android: 'Android',
}

function releaseGroupKey(release: ReleaseItem): string {
  return release.version && release.build ? `${release.version}:${release.build}` : release.id
}

function productSlug(data: ProductPayload): string {
  return data.product.slug || data.product.id
}

function pageBase(data: ProductPayload): string {
  return `${window.location.origin}/products/${productSlug(data)}`
}

function selectedRelease(variant: VariantItem, selected: ReleaseItem | null): ReleaseItem | null {
  return (
    (selected && variant.releases.find((release) => release.id === selected.id)) ||
    (selected?.version && variant.releases.find((release) => release.version === selected.version && release.build === selected.build)) ||
    (selected?.version && variant.releases.find((release) => release.version === selected.version)) ||
    variant.latest_release ||
    variant.releases[0] ||
    null
  )
}

function installLink(data: ProductPayload, release: ReleaseItem | null, platform: Platform): string {
  const params = new URLSearchParams({ platform })
  if (release) params.set('r', release.id)
  return `${pageBase(data)}?${params.toString()}`
}

function downloadNameLabel(platform: Platform, variant: VariantItem): string {
  const arch = (variant.arch || '').toLowerCase()
  if (platform === 'macos') {
    if (isAppleSiliconArch(arch)) return 'Apple 芯片'
    if (isIntelArch(arch)) return 'Intel'
    return archLabel(variant.arch) || '下载'
  }
  if (platform === 'windows') {
    if (isAppleSiliconArch(arch)) return 'ARM64'
    if (isIntelArch(arch)) return 'x64 安装程序'
    return archLabel(variant.arch) || '下载'
  }
  if (platform === 'linux') {
    const base = archLabel(variant.arch) || 'x64'
    return base
  }
  return archLabel(variant.arch) || '下载'
}

export function DesktopPage({ data, client, releaseParam }: DesktopPageProps) {
  const variants = data.variants
  const pinnedRelease = useMemo(() => {
    if (!releaseParam) return null
    for (const variant of variants) {
      const match = variant.releases.find((release) => release.id === releaseParam)
      if (match) return match
    }
    return null
  }, [variants, releaseParam])

  const versionGroups = useMemo(() => {
    const map = new Map<string, ReleaseItem>()
    for (const variant of variants) {
      for (const release of variant.releases) {
        const key = releaseGroupKey(release)
        const existing = map.get(key)
        if (!existing || new Date(release.created_at) > new Date(existing.created_at)) {
          map.set(key, release)
        }
      }
    }
    return [...map.values()].sort((left, right) => Date.parse(right.created_at) - Date.parse(left.created_at))
  }, [variants])

  const [selectedReleaseID, setSelectedReleaseID] = useState('')
  const [downloaded, setDownloaded] = useState('')
  const [copied, setCopied] = useState(false)
  const [iosCopied, setIosCopied] = useState(false)

  useEffect(() => {
    if (!downloaded) return
    const timer = window.setTimeout(() => setDownloaded(''), 4000)
    return () => window.clearTimeout(timer)
  }, [downloaded])

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 2400)
    return () => window.clearTimeout(timer)
  }, [copied])

  useEffect(() => {
    if (!iosCopied) return
    const timer = window.setTimeout(() => setIosCopied(false), 2400)
    return () => window.clearTimeout(timer)
  }, [iosCopied])

  const activeRelease =
    versionGroups.find((group) => group.id === selectedReleaseID) || pinnedRelease || versionGroups[0] || null
  const activeKey = activeRelease && releaseGroupKey(activeRelease)
  const activeVersion = activeRelease?.version
  const lines = changelogLines(activeRelease?.changelog)
  const iosVariant = pickVariant(variants, 'ios', client.arch)
  const androidVariant = pickVariant(variants, 'android', client.arch)
  const iosRelease = iosVariant ? selectedRelease(iosVariant, activeRelease) : null
  const androidRelease = androidVariant ? selectedRelease(androidVariant, activeRelease) : null

  const installPageUrl = `${pageBase(data)}`
  const iosUrl = iosVariant ? installLink(data, iosRelease, 'ios') : ''
  const androidUrl = androidVariant ? installLink(data, androidRelease, 'android') : ''
  const iosQr = useQrCode(iosUrl, 96)
  const androidQr = useQrCode(androidUrl, 96)

  function track(variant: VariantItem, release: ReleaseItem | null, href: string) {
    if (!release) return
    postEvent('click', variant.id, release.id, {
      product_id: data.product.id,
      platform: variant.platform,
      href,
      path: window.location.pathname,
    })
  }

  function download(variant: VariantItem, release: ReleaseItem | null, key: string) {
    const href = release?.actions.download
    if (!href) return
    track(variant, release, href)
    setDownloaded(key)
    const anchor = document.createElement('a')
    anchor.href = href
    anchor.rel = 'noopener'
    document.body.appendChild(anchor)
    anchor.click()
    anchor.remove()
  }

  async function copyLink() {
    const ok = await copyText(installPageUrl)
    if (ok) setCopied(true)
  }

  async function copyIosLink() {
    if (!iosUrl) return
    const ok = await copyText(iosUrl)
    if (!ok) return
    setIosCopied(true)
    if (iosVariant) track(iosVariant, iosRelease, iosUrl)
  }

  function recommendedVariant(platform: Platform, platformVariants: VariantItem[]): VariantItem | null {
    if (client.platform !== platform) return null
    const archMatch = platformVariants.find((variant) => variantMatchesArch(variant, client.arch))
    return archMatch || platformVariants[0] || null
  }

  return (
    <div className="d-page">
      <header className="d-top">
        <a className="d-wordmark" href={installPageUrl}>
          Fenfa
        </a>
        <nav className="d-nav" aria-label="快捷导航">
          <button type="button" className="d-top-link" onClick={copyLink}>
            {copied ? '已复制链接' : '复制链接'}
          </button>
          <a className="d-top-link" href="/admin">
            后台
          </a>
        </nav>
      </header>

      <main className="d-wrap">
        <section className="d-hero">
          <AppIcon product={data.product} className="app-icon app-icon--desktop" />
          <h1 className="d-app-name">{data.product.name}</h1>
          <p className="d-meta">
            {[
              activeRelease?.version,
              activeRelease?.build ? `Build ${activeRelease.build}` : '',
              formatReleaseTime(activeRelease?.created_at),
            ]
              .filter(Boolean)
              .join(' · ')}
          </p>
        </section>

        <section className="platforms" aria-label="全部平台安装包">
          <div className="grid-3">
            {DESKTOP_PLATFORMS.map((platform) => {
              const platformVariants = variants.filter((variant) => variant.platform === platform)
              if (platformVariants.length === 0) return null
              const recommended = recommendedVariant(platform, platformVariants)
              const firstRelease = selectedRelease(platformVariants[0], activeRelease)
              const fallback = activeVersion && firstRelease && firstRelease.version !== activeVersion ? `当前 ${firstRelease.version}` : ''
              return (
                <div className="plat" key={platform}>
                  <div className="plat-head">
                    <h2 className="plat-title">{PLATFORM_NAMES[platform]}</h2>
                    {client.platform === platform ? <span className="your-os">你的系统</span> : null}
                  </div>
                  <p className="plat-req">
                    {[requirementsLabel(platform, platformVariants[0].min_os, firstRelease?.min_os, undefined, platformVariants[0].arch), fallback]
                      .filter(Boolean)
                      .join(' · ')}
                  </p>
                  <div className="dl-list">
                    {platformVariants.map((variant) => {
                      const release = selectedRelease(variant, activeRelease)
                      const key = `${platform}-${variant.id}`
                      const isRecommended = recommended?.id === variant.id
                      const done = downloaded === key
                      return (
                        <button
                          key={variant.id}
                          type="button"
                          className={joinClasses('dl-btn', done && 'dl-btn--done', !done && isRecommended && 'dl-btn--rec')}
                          onClick={() => download(variant, release, key)}
                        >
                          <span className="dl-left">
                            <span aria-hidden="true">{done ? '✓' : '↓'}</span>
                            <span>
                              {downloadNameLabel(platform, variant)} <span className="dl-ext">{extLabel(variant, release)}</span>
                              {release?.notarized ? <span className="dl-ext"> · 已公证</span> : null}
                            </span>
                          </span>
                          <span className="dl-size">{done ? '已开始下载' : releaseSize(release)}</span>
                        </button>
                      )
                    })}
                  </div>
                </div>
              )
            })}
          </div>

          <div className="grid-2">
            {iosVariant ? (
              <div className="plat">
                <div className="plat-head">
                  <div className="plat-title-group">
                    <h2 className="plat-title">iOS</h2>
                    {client.ipad && iosRelease ? <span className="your-os">推荐</span> : null}
                  </div>
                  <span className={joinClasses('plat-size', isProfileExpired(iosRelease?.provisioning_profile) && 'text-danger')}>
                    {isProfileExpired(iosRelease?.provisioning_profile) ? '签名已过期' : releaseSize(iosRelease)}
                  </span>
                </div>
                <div className="mob-body">
                  <div className="mob-col">
                    <p className="mob-req">
                      {requirementsLabel('ios', iosVariant.min_os, iosRelease?.min_os, iosRelease?.provisioning_profile)}
                    </p>
                    {client.ipad && iosRelease ? (
                      <a className="mob-pill mob-pill--rec" href={iosUrl} onClick={() => track(iosVariant, iosRelease, iosUrl)}>
                        安装
                      </a>
                    ) : (
                      <button
                        type="button"
                        className={joinClasses('mob-pill', iosCopied && 'mob-pill--done')}
                        onClick={copyIosLink}
                        disabled={!iosRelease || isProfileExpired(iosRelease.provisioning_profile)}
                      >
                        <span>{iosCopied ? '已复制链接' : '复制链接'}</span>
                      </button>
                    )}
                  </div>
                  <div className="mob-qr">{iosQr ? <img src={iosQr} width={96} height={96} alt="iOS 扫码安装二维码" /> : null}</div>
                </div>
              </div>
            ) : null}

            {androidVariant ? (
              <div className="plat">
                <div className="plat-head">
                  <h2 className="plat-title">Android</h2>
                  <span className="plat-size">{releaseSize(androidRelease)}</span>
                </div>
                <div className="mob-body">
                  <div className="mob-col">
                    <p className="mob-req">
                      {[
                        requirementsLabel('android', androidVariant.min_os, androidRelease?.min_os, undefined, androidVariant.arch),
                        activeVersion && androidRelease && androidRelease.version !== activeVersion ? `当前 ${androidRelease.version}` : '',
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </p>
                    <button
                      type="button"
                      className={joinClasses('mob-pill', downloaded === 'android' && 'mob-pill--done')}
                      onClick={() => download(androidVariant, androidRelease, 'android')}
                    >
                      <span aria-hidden="true">{downloaded === 'android' ? '✓' : '↓'}</span>
                      <span>{downloaded === 'android' ? '已开始下载' : '下载 .apk'}</span>
                    </button>
                  </div>
                  <div className="mob-qr">{androidQr ? <img src={androidQr} width={96} height={96} alt="Android 扫码安装二维码" /> : null}</div>
                </div>
              </div>
            ) : null}
          </div>
        </section>

        <section className="bottom-grid" aria-label="更新内容与历史版本">
          <div>
            <h2 className="sec-h">更新内容</h2>
            {lines.length > 0 ? (
              <ul className="notes">
                {lines.map((line, index) => (
                  <li key={`${index}-${line.slice(0, 12)}`}>{line}</li>
                ))}
              </ul>
            ) : (
              <p className="notes-empty">暂无更新内容</p>
            )}
          </div>
          <div>
            <h2 className="sec-h">历史版本</h2>
            <div className="ver-list">
              {versionGroups.map((group) => {
                const expired = isProfileExpired(group.provisioning_profile)
                const key = releaseGroupKey(group)
                return (
                  <button
                    key={key}
                    type="button"
                    className={joinClasses('ver-row', key === activeKey && 'ver-row--on')}
                    onClick={() => setSelectedReleaseID(group.id)}
                  >
                    <span>
                      {group.version || '未填写版本号'}
                      {group.build ? ` · Build ${group.build}` : ''}
                    </span>
                    <span className="release-history-meta">
                      {expired ? <span className="text-danger">已过期</span> : null}
                      <time dateTime={group.created_at}>{formatReleaseTime(group.created_at)}</time>
                    </span>
                  </button>
                )
              })}
            </div>
          </div>
        </section>
      </main>
    </div>
  )
}

export function mobilePlatformFromQuery(value: string | null): Platform | null {
  if (value === 'ios' || value === 'android' || value === 'macos' || value === 'windows' || value === 'linux') {
    return value
  }
  return null
}


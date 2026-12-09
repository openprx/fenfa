import { useEffect, useMemo, useState } from 'react'
import { AppIcon } from './AppIcon'
import { Icon } from './Icon'
import { Sheet } from './Sheet'
import { useQrCode } from '../hooks/useQrCode'
import {
  markProfileStarted,
  profileStartedRecently,
  useUdidStatus,
} from '../hooks/useUdidStatus'
import { copyText, postEvent } from '../lib/api'
import type { ClientInfo } from '../lib/platform'
import { archLabel } from '../lib/platform'
import {
  changelogLines,
  cleanMinOS,
  extLabel,
  firstLine,
  formatDate,
  formatReleaseTime,
  isProfileExpired,
  joinClasses,
  platformLabel,
  releaseMeta,
  releaseSize,
} from '../lib/format'
import type { ProductPayload, ReleaseItem, SheetKind, VariantItem } from '../types'

type Phase = 'unbound' | 'profile' | 'waiting' | 'ready' | 'done'

interface MobilePageProps {
  data: ProductPayload
  variant: VariantItem
  release: ReleaseItem
  latest: ReleaseItem | null
  pinned: boolean
  client: ClientInfo
}

function cleanCurrentUrl(): string {
  const url = new URL(window.location.href)
  url.searchParams.delete('udid_bound')
  url.searchParams.delete('variant')
  return url.toString()
}

function buildUrl(overrides: Record<string, string | null>): string {
  const url = new URL(window.location.href)
  url.searchParams.delete('udid_bound')
  url.searchParams.delete('variant')
  for (const [key, value] of Object.entries(overrides)) {
    if (value === null || value === '') url.searchParams.delete(key)
    else url.searchParams.set(key, value)
  }
  return `${url.pathname}${url.search}`
}

function navigate(overrides: Record<string, string | null>) {
  window.location.href = buildUrl(overrides)
}

function latestUsableRelease(variant: VariantItem): ReleaseItem | null {
  const usable = variant.releases.find((item) => !isProfileExpired(item.provisioning_profile))
  return usable || variant.releases[0] || null
}

export function MobilePage({ data, variant, release, latest, pinned, client }: MobilePageProps) {
  const [sheet, setSheet] = useState<SheetKind>('')
  const [copied, setCopied] = useState(false)
  const [phase, setPhase] = useState<Phase>(() => {
    if (variant.platform !== 'ios') return 'ready'
    if (release.provisioning_profile?.provisions_all_devices) return 'ready'
    if (profileStartedRecently()) return 'profile'
    return 'unbound'
  })
  const [started, setStarted] = useState(false)
  const [progress, setProgress] = useState(false)

  const isIOS = variant.platform === 'ios'
  const isAndroid = variant.platform === 'android'
  const tablet = isIOS && client.ipad
  const expired = isIOS && isProfileExpired(release.provisioning_profile)
  const webview = isIOS && Boolean(client.inAppBrowser)
  const needsRegistration = isIOS && !release.provisioning_profile?.provisions_all_devices
  const udid = useUdidStatus(needsRegistration ? variant.id : '', release.id)
  const checkingRegistration = needsRegistration && phase === 'unbound' && udid.checking

  useEffect(() => {
    if (!needsRegistration || expired || webview) return
    if (phase === 'done') return
    if (udid.checking) return
    if (udid.eligibility === 'unavailable') {
      setPhase('waiting')
      return
    }
    if (udid.bound) setPhase('ready')
    else if (phase !== 'profile') setPhase('unbound')
  }, [needsRegistration, expired, webview, udid.bound, udid.eligibility, udid.checking, phase])

  useEffect(() => {
    if (!needsRegistration || expired || webview) return
    if (phase !== 'profile' && phase !== 'waiting') return
    const timer = window.setInterval(() => {
      void udid.refresh()
    }, 3000)
    return () => window.clearInterval(timer)
  }, [needsRegistration, expired, webview, phase, udid.refresh])

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 2400)
    return () => window.clearTimeout(timer)
  }, [copied])

  const shareUrl = cleanCurrentUrl()
  const qr = useQrCode(shareUrl, 172)
  const lines = changelogLines(release.changelog)
  const metaParts = [
    pinned ? '固定版本' : '',
    release.version,
    release.build ? `Build ${release.build}` : '',
    releaseSize(release),
    release.min_os ? `${platformLabel(variant.platform)} ${cleanMinOS(release.min_os)}+` : '',
  ].filter(Boolean)

  const latestLinkRelease = latest && latest.id !== release.id ? latest : null
  const canInstall = Boolean(release.actions.ios_install)

  function track(type: string, href: string) {
    postEvent(type, variant.id, release.id, {
      product_id: data.product.id,
      platform: variant.platform,
      href,
      path: window.location.pathname,
    })
  }

  async function handleCopy(value: string) {
    const ok = await copyText(value)
    if (ok) setCopied(true)
  }

  function startProfile() {
    markProfileStarted()
    setPhase('profile')
    const params = new URLSearchParams({ variant: variant.id })
    if (release.id) params.set('release', release.id)
    const href = `/udid/profile.mobileconfig?${params.toString()}`
    track('bind', href)
    window.location.href = href
  }

  function primaryAction() {
    if (phase === 'unbound') {
      startProfile()
      return
    }
    if (phase === 'profile') {
      setProgress(true)
      void udid.refresh().finally(() => window.setTimeout(() => setProgress(false), 600))
      return
    }
    if (phase === 'waiting') {
      setProgress(true)
      void udid.refresh().finally(() => window.setTimeout(() => setProgress(false), 600))
      return
    }
    if (phase === 'ready') {
      if (!canInstall) return
      track('install', release.actions.ios_install || '')
      setPhase('done')
      window.location.href = release.actions.ios_install || ''
    }
  }

  function subAction() {
    if (phase === 'profile') {
      startProfile()
      return
    }
    if (phase === 'waiting' && !udid.bound) {
      startProfile()
      return
    }
    if (phase === 'done') {
      setPhase('ready')
    }
  }

  function downloadAndroid() {
    const href = release.actions.download || ''
    if (!href) return
    track('download', href)
    setStarted(true)
    const anchor = document.createElement('a')
    anchor.href = href
    anchor.rel = 'noopener'
    document.body.appendChild(anchor)
    anchor.click()
    anchor.remove()
  }

  if (webview) {
    return <WebViewState data={data} release={release} tablet={tablet} copied={copied} onCopy={() => handleCopy(shareUrl)} />
  }

  if (expired) {
    const fallback = latestUsableRelease(variant)
    const href = fallback && fallback.id !== latest?.id ? buildUrl({ r: fallback.id }) : buildUrl({ r: null })
    return (
      <ExpiredState
        data={data}
        release={release}
        tablet={tablet}
        href={href}
        fallbackVersion={fallback?.version || ''}
        copied={copied}
        onCopy={() => handleCopy(release.id)}
      />
    )
  }

  if (isIOS && phase === 'waiting') {
    return (
      <WaitingState
        data={data}
        tablet={tablet}
        bound={udid.bound}
        checking={progress || udid.checking}
        onCheck={() => {
          setProgress(true)
          void udid.refresh().finally(() => window.setTimeout(() => setProgress(false), 500))
        }}
        backHref={buildUrl({ r: pinned ? release.id : null, platform: 'ios' })}
      />
    )
  }

  const statusText = isAndroid
    ? started
      ? '下载完成后点击通知栏安装包'
      : ''
    : phase === 'profile'
      ? '请在「设置」安装描述文件'
      : phase === 'done'
        ? '返回主屏幕查看进度'
        : ''
  const statusClass = isAndroid
    ? 'status-line status-line--ready'
    : phase === 'profile'
      ? 'status-line status-line--accent'
      : phase === 'done'
        ? 'status-line status-line--ready'
        : 'status-line'

  let ctaLabel = '安装'
  if (isAndroid) ctaLabel = started ? '已开始下载' : '下载安装包'
  else if (phase === 'unbound') ctaLabel = checkingRegistration ? '正在检查…' : '登记此设备'
  else if (phase === 'profile') ctaLabel = progress ? '正在检查…' : '我已完成登记'
  else if (phase === 'done') ctaLabel = '已发起安装'
  else if (!canInstall) ctaLabel = '暂不可安装'

  const ctaClass = joinClasses(
    'cta',
    isAndroid && started && 'cta--done',
    !isAndroid && phase === 'done' && 'cta--done',
    !isAndroid && (phase === 'profile' || (phase === 'ready' && !canInstall)) && 'cta--secondary',
    !isAndroid && phase === 'ready' && canInstall && 'cta--primary',
    isAndroid && !started && 'cta--primary',
    !isAndroid && phase === 'unbound' && 'cta--primary',
  )

  const showSubAction = (isAndroid && started) || (!isAndroid && (phase === 'profile' || phase === 'done'))
  let subLabel = ''
  if (isAndroid && started) subLabel = '重新下载'
  else if (phase === 'profile') subLabel = '重新下载描述文件'
  else if (phase === 'done') subLabel = '重新发起'

  function onCta() {
    if (isAndroid) {
      if (started) {
        setStarted(false)
        window.setTimeout(downloadAndroid, 60)
      } else {
        downloadAndroid()
      }
      return
    }
    primaryAction()
  }

  return (
    <div className={joinClasses('m-page', tablet && 'm-page--tablet')}>
      <header className="m-top">
        <span className="wordmark">Fenfa</span>
        <div className="m-top-right">
          {pinned && latestLinkRelease ? (
            <a className="latest-link" href={buildUrl({ r: null })}>
              最新 {latestLinkRelease.version} →
            </a>
          ) : null}
          <button
            type="button"
            className="icon-btn"
            onClick={() => setSheet('share')}
            aria-label="分享与二维码"
          >
            <Icon name="share" />
          </button>
        </div>
      </header>

      <section className="m-hero">
        <AppIcon product={data.product} done={(!isAndroid && phase === 'done') || (isAndroid && started)} />
        <h1 className="m-app-name">{data.product.name}</h1>
        <p className="m-meta">{metaParts.join(' · ')}</p>
        {pinned && firstLine(release.changelog) ? <p className="m-note">{firstLine(release.changelog)}</p> : null}

        {statusText ? (
          <p className={statusClass} role="status" aria-live="polite">
            <span className="dot" aria-hidden="true" />
            <span>{statusText}</span>
          </p>
        ) : null}

        <div className="m-action-area">
          <button
            type="button"
            className={ctaClass}
            disabled={checkingRegistration || (phase === 'done' && !isAndroid) || (!isAndroid && phase === 'ready' && !canInstall)}
            onClick={onCta}
          >
            {((!isAndroid && phase === 'done') || (isAndroid && started)) && <Icon name="check" size={18} />}
            <span>{ctaLabel}</span>
          </button>
          {showSubAction ? (
            <button type="button" className="sub-action" onClick={isAndroid ? () => setStarted(false) : subAction}>
              {subLabel}
            </button>
          ) : null}
        </div>
      </section>

      <section className="notes-wrap" aria-label="更新内容">
        {tablet ? <h2 className="tablet-notes-title">更新内容</h2> : null}
        <div className="notes-scroll">
          {lines.length > 0 ? (
            <ul className="notes-list">
              {lines.map((line, index) => (
                <li key={`${index}-${line.slice(0, 12)}`}>{line}</li>
              ))}
            </ul>
          ) : (
            <p className="notes-empty">暂无更新内容</p>
          )}
        </div>
        <div className="notes-fade" aria-hidden="true" />
      </section>

      <nav className="m-foot" aria-label="历史版本与其他平台">
        <button type="button" className="foot-link" onClick={() => setSheet('history')}>
          历史版本
        </button>
        <button type="button" className="foot-link" onClick={() => setSheet('platforms')}>
          其他平台
        </button>
      </nav>

      {sheet === 'history' ? (
        <Sheet title="历史版本" onClose={() => setSheet('')}>
          <div className="sheet-list">
            {variant.releases.map((item) => {
              const itemExpired = isProfileExpired(item.provisioning_profile)
              const current = item.id === release.id
              return (
                <button
                  key={item.id}
                  type="button"
                  className="sheet-row"
                  onClick={() => {
                    setSheet('')
                    if (!current) navigate({ r: item.id, platform: variant.platform })
                  }}
                >
                  <span>
                    <span className="sheet-row-title">
                      {item.version}
                      {item.build ? ` · Build ${item.build}` : ''}
                    </span>
                    <span className={joinClasses('sheet-row-sub', itemExpired && 'text-danger')}>
                      {itemExpired ? '签名已过期' : firstLine(item.changelog) || releaseMeta(item)}
                    </span>
                  </span>
                  <span className="release-history-meta sheet-tag">
                    {current ? <span className="sheet-tag--current">当前</span> : null}
                    <time dateTime={item.created_at}>{formatReleaseTime(item.created_at)}</time>
                  </span>
                </button>
              )
            })}
          </div>
        </Sheet>
      ) : null}

      {sheet === 'platforms' ? (
        <Sheet title="选择平台" onClose={() => setSheet('')}>
          <div className="sheet-list">
            {data.variants.map((other) => {
              const otherRelease =
                other.releases.find((item) => item.id === release.id) || other.latest_release || other.releases[0] || null
              const current = other.id === variant.id
              return (
                <button
                  key={other.id}
                  type="button"
                  className="sheet-row"
                  onClick={() => {
                    setSheet('')
                    if (current) return
                    const next: Record<string, string | null> = { platform: other.platform }
                    if (otherRelease) next.r = otherRelease.id
                    navigate(next)
                  }}
                >
                  <span>
                    <span className="sheet-row-title">{platformName(other.platform)}</span>
                    <span className="sheet-row-sub">
                      {[
                        otherRelease?.version || '',
                        archLabel(other.arch),
                        extLabel(other, otherRelease),
                        releaseSize(otherRelease),
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                  </span>
                  <span className={current ? 'sheet-tag sheet-tag--current' : 'sheet-tag'}>
                    {current ? '当前' : '›'}
                  </span>
                </button>
              )
            })}
          </div>
        </Sheet>
      ) : null}

      {sheet === 'share' ? (
        <Sheet title="分享安装页" onClose={() => setSheet('')}>
          <div className="qr-wrap">{qr ? <img src={qr} width={172} height={172} alt="安装页二维码" /> : null}</div>
          <button type="button" className="cta cta--primary" onClick={() => handleCopy(shareUrl)}>
            {copied ? '已复制链接' : '复制链接'}
          </button>
        </Sheet>
      ) : null}
    </div>
  )
}

function platformName(platform: string): string {
  const labels: Record<string, string> = {
    ios: 'iOS',
    android: 'Android',
    macos: 'macOS',
    windows: 'Windows',
    linux: 'Linux',
  }
  return labels[platform] || platform
}

function WebViewState({
  data,
  release,
  tablet,
  copied,
  onCopy,
}: {
  data: ProductPayload
  release: ReleaseItem
  tablet: boolean
  copied: boolean
  onCopy: () => void
}) {
  return (
    <div className={joinClasses('m-page', 'state-page', tablet && 'm-page--tablet')}>
      <header className="m-top">
        <span className="wordmark">Fenfa</span>
        <span className="safari-cue">
          <span>点右上角在 Safari 打开</span>
          <Icon name="safari" size={16} />
        </span>
      </header>
      <main className="state-stage">
        <AppIcon product={data.product} className="app-icon app-icon--state" />
        <h1 className="m-app-name">{data.product.name}</h1>
        <p className="m-meta">{releaseMeta(release)}</p>
        <p className="state-hint">请在 Safari 中打开以继续安装</p>
        <button type="button" className={joinClasses('cta', copied ? 'cta--done' : 'cta--primary', 'cta--wide')} onClick={onCopy}>
          {copied ? '已复制链接' : '复制安装链接'}
        </button>
      </main>
    </div>
  )
}

function ExpiredState({
  data,
  release,
  tablet,
  href,
  fallbackVersion,
  copied,
  onCopy,
}: {
  data: ProductPayload
  release: ReleaseItem
  tablet: boolean
  href: string
  fallbackVersion: string
  copied: boolean
  onCopy: () => void
}) {
  const expiration = release.provisioning_profile?.expiration_date
  const date = formatDate(expiration)
  return (
    <div className={joinClasses('m-page', 'state-page', tablet && 'm-page--tablet')}>
      <header className="m-top">
        <span className="wordmark">Fenfa</span>
        <span />
      </header>
      <main className="state-stage">
        <AppIcon product={data.product} className="app-icon app-icon--state" faded />
        <h1 className="m-app-name">{data.product.name}</h1>
        <p className="m-meta">{releaseMeta(release)}</p>
        <p className="status-line status-line--danger" role="alert">
          <span className="dot" aria-hidden="true" />
          <span>签名已于 {date} 过期</span>
        </p>
        <a className="cta cta--primary cta--wide" href={href}>
          {fallbackVersion ? `前往可用版本 ${fallbackVersion}` : '查看最新版本'}
        </a>
      </main>
      <footer className="state-foot">
        <button type="button" className="foot-link" onClick={onCopy}>
          {copied ? `已复制构建号 ${release.id}` : '复制构建号反馈'}
        </button>
      </footer>
    </div>
  )
}

function WaitingState({
  data,
  tablet,
  bound,
  checking,
  onCheck,
  backHref,
}: {
  data: ProductPayload
  tablet: boolean
  bound: boolean
  checking: boolean
  onCheck: () => void
  backHref: string
}) {
  return (
    <div className={joinClasses('m-page', 'state-page', tablet && 'm-page--tablet')}>
      <header className="m-top">
        <span className="wordmark">Fenfa</span>
        <span />
      </header>
      <main className="state-stage">
        <AppIcon product={data.product} className="app-icon app-icon--state" />
        <h1 className="m-app-name">{data.product.name}</h1>
        <p className="m-meta">{bound ? '已登记 · 等待可用签名' : '当前版本无法直接安装'}</p>
        <p className="status-line status-line--wait" role="status" aria-live="polite">
          <span className="dot" aria-hidden="true" />
          <span>等待新签名包</span>
        </p>
        <button type="button" className="cta cta--primary cta--wide" onClick={onCheck} disabled={checking}>
          {checking ? '正在检查…' : '重新检查'}
        </button>
      </main>
      <footer className="state-foot">
        <a className="foot-link" href={backHref}>
          返回主安装页
        </a>
      </footer>
    </div>
  )
}

export function selectMobileRelease(variant: VariantItem, releaseID: string): ReleaseItem {
  return (
    variant.releases.find((item) => item.id === releaseID) ||
    variant.latest_release ||
    variant.releases[0]
  )
}

export function releaseListTitle(release: ReleaseItem): string {
  return [release.version, release.build ? `Build ${release.build}` : ''].filter(Boolean).join(' · ')
}

export function useMobileRelease(variant: VariantItem, releaseID: string): ReleaseItem {
  return useMemo(() => selectMobileRelease(variant, releaseID), [variant, releaseID])
}

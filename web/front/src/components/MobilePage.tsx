import { useEffect, useRef, useState, type ReactNode } from 'react'
import { AppIcon } from './AppIcon'
import { Icon } from './Icon'
import { Sheet } from './Sheet'
import { markProfileStarted, profileStartedRecently, useQrCode, useUdidStatus } from '../hooks'
import { copyText, lanLink, postEvent, probeLAN, triggerDownload } from '../lib/api'
import { archLabel, type ClientInfo } from '../lib/platform'
import {
  changelogLines, cleanMinOS, extLabel, firstLine, formatDate, formatReleaseTime,
  isProfileExpired, joinClasses, platformLabel, releaseLabel, releaseMeta, releaseSize,
} from '../lib/format'
import type { ProductPayload, ReleaseItem, SheetKind, VariantItem } from '../types'

type Phase = 'unbound' | 'profile' | 'waiting' | 'ready' | 'done'

function buildUrl(overrides: Record<string, string | null> = {}, full = false): string {
  const url = new URL(window.location.href)
  url.searchParams.delete('udid_bound'); url.searchParams.delete('variant')
  for (const [k, v] of Object.entries(overrides)) { if (!v) url.searchParams.delete(k); else url.searchParams.set(k, v) }
  return full ? url.toString() : `${url.pathname}${url.search}`
}
const navigate = (o: Record<string, string | null>) => { window.location.href = buildUrl(o) }

function StatePage({ data, tablet, topRight, faded, meta, children, footer }: {
  data: ProductPayload; tablet: boolean; topRight?: ReactNode; faded?: boolean; meta: string; children: ReactNode; footer?: ReactNode
}) {
  return (
    <div className={joinClasses('m-page', 'state-page', tablet && 'm-page--tablet')}>
      <header className="m-top"><span className="wordmark">Fenfa</span>{topRight || <span />}</header>
      <main className="state-stage">
        <AppIcon product={data.product} className="app-icon app-icon--state" faded={faded} />
        <h1 className="m-app-name">{data.product.name}</h1>
        <p className="m-meta">{meta}</p>
        {children}
      </main>
      {footer ? <footer className="state-foot">{footer}</footer> : null}
    </div>
  )
}

export function MobilePage({ data, variant, release, latest, pinned, client }: {
  data: ProductPayload; variant: VariantItem; release: ReleaseItem; latest: ReleaseItem | null; pinned: boolean; client: ClientInfo
}) {
  const [sheet, setSheet] = useState<SheetKind>('')
  const [copied, setCopied] = useState(false)
  const [phase, setPhase] = useState<Phase>(() =>
    variant.platform !== 'ios' || release.provisioning_profile?.provisions_all_devices ? 'ready'
      : profileStartedRecently() ? 'profile' : 'unbound',
  )
  const [started, setStarted] = useState(false)
  const [progress, setProgress] = useState(false)
  const [preparedLAN, setPreparedLAN] = useState<string | null>(null)
  const [probingLAN, setProbingLAN] = useState(false)
  const [usedLAN, setUsedLAN] = useState(false)
  const lanProbe = useRef<AbortController | null>(null)

  const isIOS = variant.platform === 'ios'
  const isAndroid = variant.platform === 'android'
  const tablet = isIOS && client.ipad
  const expired = isIOS && isProfileExpired(release.provisioning_profile)
  const webview = isIOS && Boolean(client.inAppBrowser)
  const needsReg = isIOS && !release.provisioning_profile?.provisions_all_devices
  const udid = useUdidStatus(needsReg ? variant.id : '', release.id)
  const checkingReg = needsReg && phase === 'unbound' && udid.checking
  useEffect(() => () => lanProbe.current?.abort(), [])

  useEffect(() => {
    if (!needsReg || expired || webview || phase === 'done' || udid.checking) return
    if (udid.eligibility === 'unavailable') setPhase('waiting')
    else if (udid.bound) setPhase('ready')
    else if (phase !== 'profile') setPhase('unbound')
  }, [needsReg, expired, webview, udid.bound, udid.eligibility, udid.checking, phase])

  useEffect(() => {
    if (!needsReg || expired || webview || (phase !== 'profile' && phase !== 'waiting')) return
    const t = window.setInterval(() => void udid.refresh(), 3000)
    return () => window.clearInterval(t)
  }, [needsReg, expired, webview, phase, udid.refresh])

  useEffect(() => { if (!copied) return; const t = window.setTimeout(() => setCopied(false), 2400); return () => window.clearTimeout(t) }, [copied])

  const shareUrl = buildUrl({}, true)
  const qr = useQrCode(shareUrl, 172)
  const lines = changelogLines(release.changelog)
  const metaParts = [pinned ? '固定版本' : '', release.version, release.build ? `Build ${release.build}` : '', releaseSize(release), release.min_os ? `${platformLabel(variant.platform)} ${cleanMinOS(release.min_os)}+` : ''].filter(Boolean)
  const latestLinkRelease = latest && latest.id !== release.id ? latest : null
  const canInstall = Boolean(release.actions.ios_install)
  const track = (type: string, href: string) => postEvent(type, variant.id, release.id, { product_id: data.product.id, platform: variant.platform, href, path: window.location.pathname })
  const handleCopy = async (v: string) => { if (await copyText(v)) setCopied(true) }
  const refreshWithProgress = (delay = 600) => { setProgress(true); void udid.refresh().finally(() => window.setTimeout(() => setProgress(false), delay)) }

  function startProfile() {
    markProfileStarted(); setPhase('profile')
    const p = new URLSearchParams({ variant: variant.id })
    if (release.id) p.set('release', release.id)
    const href = `/udid/profile.mobileconfig?${p.toString()}`
    track('bind', href); window.location.href = href
  }
  function downloadAndroid(ticket = '') {
    const href = release.actions.download || ''
    if (href) { track('download', href); setStarted(true); setUsedLAN(Boolean(ticket)); triggerDownload(lanLink(href, ticket)) }
  }

  function installIOS(ticket = '') {
    const href = release.actions.ios_install || ''
    const manifest = release.actions.ios_manifest
    track('install', href)
    setPhase('done')
    setUsedLAN(Boolean(ticket && manifest))
    window.location.href = ticket && manifest
      ? `itms-services://?action=download-manifest&url=${encodeURIComponent(lanLink(manifest, ticket))}`
      : href
  }

  if (webview) {
    return (
      <StatePage data={data} tablet={tablet} meta={releaseMeta(release)} topRight={<span className="safari-cue"><span>点右上角在 Safari 打开</span><Icon name="safari" size={16} /></span>}>
        <p className="state-hint">请在 Safari 中打开以继续安装</p>
        <button type="button" className={joinClasses('cta', copied ? 'cta--done' : 'cta--primary', 'cta--wide')} onClick={() => handleCopy(shareUrl)}>{copied ? '已复制链接' : '复制安装链接'}</button>
      </StatePage>
    )
  }
  if (expired) {
    const fb = variant.releases.find((i) => !isProfileExpired(i.provisioning_profile)) || variant.releases[0] || null
    const href = fb && fb.id !== latest?.id ? buildUrl({ r: fb.id }) : buildUrl({ r: null })
    return (
      <StatePage data={data} tablet={tablet} faded meta={releaseMeta(release)} footer={<button type="button" className="foot-link" onClick={() => handleCopy(release.id)}>{copied ? `已复制构建号 ${release.id}` : '复制构建号反馈'}</button>}>
        <p className="status-line status-line--danger" role="alert"><span className="dot" aria-hidden="true" /><span>签名已于 {formatDate(release.provisioning_profile?.expiration_date)} 过期</span></p>
        <a className="cta cta--primary cta--wide" href={href}>{fb?.version ? `前往可用版本 ${fb.version}` : '查看最新版本'}</a>
      </StatePage>
    )
  }
  if (isIOS && phase === 'waiting') {
    return (
      <StatePage data={data} tablet={tablet} meta={udid.bound ? '已登记 · 等待可用签名' : '当前版本无法直接安装'} footer={<a className="foot-link" href={buildUrl({ r: pinned ? release.id : null, platform: 'ios' })}>返回主安装页</a>}>
        <p className="status-line status-line--wait" role="status" aria-live="polite"><span className="dot" aria-hidden="true" /><span>等待新签名包</span></p>
        <button type="button" className="cta cta--primary cta--wide" onClick={() => refreshWithProgress(500)} disabled={progress || udid.checking}>{progress || udid.checking ? '正在检查…' : '重新检查'}</button>
      </StatePage>
    )
  }

  const isDone = (!isAndroid && phase === 'done') || (isAndroid && started)
  const statusText = isAndroid ? (started ? '下载完成后点击通知栏安装包' : '') : phase === 'profile' ? '请在「设置」安装描述文件' : phase === 'done' ? '返回主屏幕查看进度' : ''
  const statusClass = joinClasses('status-line', isAndroid || phase === 'done' ? 'status-line--ready' : phase === 'profile' && 'status-line--accent')
  const ctaLabel = probingLAN ? '正在选择下载线路…' : isAndroid ? (started ? '已开始下载' : '下载安装包')
    : phase === 'unbound' ? (checkingReg ? '正在检查…' : '登记此设备')
    : phase === 'profile' ? (progress ? '正在检查…' : '我已完成登记')
    : phase === 'done' ? '已发起安装' : canInstall ? (preparedLAN === null ? '安装' : '继续安装') : '暂不可安装'
  const ctaClass = joinClasses('cta', isDone && 'cta--done', !isAndroid && (phase === 'profile' || (phase === 'ready' && !canInstall)) && 'cta--secondary', ((!isAndroid && (phase === 'unbound' || (phase === 'ready' && canInstall))) || (isAndroid && !started)) && 'cta--primary')
  const subLabel = isAndroid && started ? '重新下载' : phase === 'profile' ? '重新下载描述文件' : phase === 'done' ? '重新发起' : ''

  async function startDownload() {
    const start = isAndroid ? downloadAndroid : installIOS
    if (preparedLAN !== null) {
      setPreparedLAN(null)
      start(preparedLAN)
      return
    }
    if (!release.lan_cache || !release.actions.download || (isAndroid && started)) {
      start()
      return
    }
    const controller = new AbortController()
    lanProbe.current = controller
    setProbingLAN(true)
    const ticket = await probeLAN(release.actions.download, controller.signal)
    if (controller.signal.aborted) return
    lanProbe.current = null
    setProbingLAN(false)
    // Some browsers require a fresh tap to open the iOS system installer.
    if (!isAndroid && navigator.userActivation?.isActive !== true) setPreparedLAN(ticket)
    else start(ticket)
  }

  function onCta() {
    if (isAndroid) { void startDownload(); return }
    if (phase === 'unbound') startProfile()
    else if (phase === 'profile' || phase === 'waiting') refreshWithProgress()
    else if (phase === 'ready' && canInstall) void startDownload()
  }

  return (
    <div className={joinClasses('m-page', tablet && 'm-page--tablet')}>
      <header className="m-top">
        <span className="wordmark">Fenfa</span>
        <div className="m-top-right">
          {pinned && latestLinkRelease ? <a className="latest-link" href={buildUrl({ r: null })}>最新 {latestLinkRelease.version} →</a> : null}
          <button type="button" className="icon-btn" onClick={() => setSheet('share')} aria-label="分享与二维码"><Icon name="share" /></button>
        </div>
      </header>
      <section className="m-hero">
        <AppIcon product={data.product} done={isDone} />
        <h1 className="m-app-name">{data.product.name}</h1>
        <p className="m-meta">{metaParts.join(' · ')}</p>
        {pinned && firstLine(release.changelog) ? <p className="m-note">{firstLine(release.changelog)}</p> : null}
        {statusText ? <p className={statusClass} role="status" aria-live="polite"><span className="dot" aria-hidden="true" /><span>{statusText}</span></p> : null}
        <div className="m-action-area">
          <button type="button" className={ctaClass} onClick={onCta} disabled={probingLAN || checkingReg || (!isAndroid && (phase === 'done' || (phase === 'ready' && !canInstall)))}>
            {isDone && <Icon name="check" size={18} />}<span>{ctaLabel}</span>
          </button>
          {usedLAN && isDone ? (
            <button type="button" className="sub-action" onClick={() => isAndroid ? downloadAndroid() : installIOS()}>使用公网重新下载</button>
          ) : subLabel ? <button type="button" className="sub-action" onClick={isAndroid ? () => setStarted(false) : () => (phase === 'done' ? setPhase('ready') : startProfile())}>{subLabel}</button> : null}
        </div>
      </section>
      <section className="notes-wrap" aria-label="更新内容">
        {tablet ? <h2 className="tablet-notes-title">更新内容</h2> : null}
        <div className="notes-scroll">
          {lines.length > 0 ? <ul className="notes-list">{lines.map((l, i) => <li key={`${i}-${l.slice(0, 12)}`}>{l}</li>)}</ul> : <p className="notes-empty">暂无更新内容</p>}
        </div>
        <div className="notes-fade" aria-hidden="true" />
      </section>
      <nav className="m-foot" aria-label="历史版本与其他平台">
        <button type="button" className="foot-link" onClick={() => setSheet('history')}>历史版本</button>
        <button type="button" className="foot-link" onClick={() => setSheet('platforms')}>其他平台</button>
      </nav>

      {sheet === 'history' ? (
        <Sheet title="历史版本" onClose={() => setSheet('')}>
          <div className="sheet-list">
            {variant.releases.map((item) => {
              const exp = isProfileExpired(item.provisioning_profile), cur = item.id === release.id
              return (
                <button key={item.id} type="button" className="sheet-row" onClick={() => { setSheet(''); if (!cur) navigate({ r: item.id, platform: variant.platform }) }}>
                  <span>
                    <span className="sheet-row-title">{item.version}{item.build ? ` · Build ${item.build}` : ''}</span>
                    <span className={joinClasses('sheet-row-sub', exp && 'text-danger')}>{exp ? '签名已过期' : firstLine(item.changelog) || releaseMeta(item)}</span>
                  </span>
                  <span className="release-history-meta sheet-tag">{cur ? <span className="sheet-tag--current">当前</span> : null}<time dateTime={item.created_at}>{formatReleaseTime(item.created_at)}</time></span>
                </button>
              )
            })}
          </div>
        </Sheet>
      ) : sheet === 'platforms' ? (
        <Sheet title="选择平台" onClose={() => setSheet('')}>
          <div className="sheet-list">
            {data.variants.map((other) => {
              const rel = other.releases.find((i) => i.id === release.id) || other.latest_release || other.releases[0] || null
              const cur = other.id === variant.id
              return (
                <button key={other.id} type="button" className="sheet-row" onClick={() => { setSheet(''); if (!cur) navigate({ platform: other.platform, r: rel?.id || null }) }}>
                  <span>
                    <span className="sheet-row-title">{platformLabel(other.platform)}</span>
                    <span className="sheet-row-sub">{[releaseLabel(rel), archLabel(other.arch), extLabel(other, rel), releaseSize(rel)].filter(Boolean).join(' · ')}</span>
                  </span>
                  <span className={cur ? 'sheet-tag sheet-tag--current' : 'sheet-tag'}>{cur ? '当前' : '›'}</span>
                </button>
              )
            })}
          </div>
        </Sheet>
      ) : sheet === 'share' ? (
        <Sheet title="分享安装页" onClose={() => setSheet('')}>
          <div className="qr-wrap">{qr ? <img src={qr} width={172} height={172} alt="安装页二维码" /> : null}</div>
          <button type="button" className="cta cta--primary" onClick={() => handleCopy(shareUrl)}>{copied ? '已复制链接' : '复制链接'}</button>
        </Sheet>
      ) : null}
    </div>
  )
}

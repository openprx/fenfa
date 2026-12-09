import { useEffect, useMemo, useState } from 'react'
import { DesktopPage, mobilePlatformFromQuery } from './components/DesktopPage'
import { MobilePage } from './components/MobilePage'
import { useClientInfo } from './hooks/useClientInfo'
import { useMediaQuery } from './hooks/useMediaQuery'
import { fetchProduct } from './lib/api'
import type { ClientInfo } from './lib/platform'
import { pickVariant } from './lib/platform'
import type { Platform, ProductPayload, ReleaseItem, VariantItem } from './types'

function productKeyFromPath(): string {
  const parts = window.location.pathname.split('/').filter(Boolean)
  if (parts[0] === 'products' && parts[1]) return decodeURIComponent(parts[1])
  return ''
}

function chooseMobileVariant(
  variants: VariantItem[],
  client: ClientInfo,
  requested: Platform | null,
): VariantItem | null {
  if (requested === 'ios' || requested === 'android') {
    return pickVariant(variants, requested, client.arch)
  }
  if (client.platform === 'ios') return pickVariant(variants, 'ios', client.arch)
  if (client.platform === 'android') return pickVariant(variants, 'android', client.arch)
  return pickVariant(variants, 'ios', client.arch) || pickVariant(variants, 'android', client.arch)
}

function releaseFor(variant: VariantItem, releaseID: string): ReleaseItem | null {
  if (!releaseID) return variant.latest_release || variant.releases[0] || null
  return variant.releases.find((release) => release.id === releaseID) || variant.latest_release || variant.releases[0] || null
}

export function App() {
  const [data, setData] = useState<ProductPayload | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const client = useClientInfo()
  const desktopLayout = useMediaQuery('(min-width: 768px)')

  const params = useMemo(() => new URLSearchParams(window.location.search), [])
  const releaseParam = params.get('r') || ''
  const requestedPlatform = mobilePlatformFromQuery(params.get('platform'))
  const key = productKeyFromPath()

  useEffect(() => {
    if (!key) {
      setLoading(false)
      setError('未指定产品')
      return
    }
    const controller = new AbortController()
    setLoading(true)
    setError('')
    fetchProduct(key, controller.signal)
      .then((payload) => {
        setData(payload)
        setLoading(false)
        document.title = `${payload.product.name} · Fenfa`
      })
      .catch((err: unknown) => {
        if (controller.signal.aborted) return
        setLoading(false)
        setError(err instanceof Error ? err.message : '加载失败')
      })
    return () => controller.abort()
  }, [key])

  if (loading) {
    return (
      <div className="state-panel">
        <div className="spinner" aria-hidden="true" />
        <p>正在打开安装页…</p>
      </div>
    )
  }

  if (error || !data) {
    return (
      <div className="state-panel state-panel--error">
        <span className="wordmark">Fenfa</span>
        <h1>无法打开此安装页</h1>
        <p>{error || '产品不存在或尚未公开'}</p>
      </div>
    )
  }

  const requestedIsDesktop =
    requestedPlatform === 'macos' || requestedPlatform === 'windows' || requestedPlatform === 'linux'
  const mobileVariant = chooseMobileVariant(data.variants, client, requestedPlatform)

  // iPadOS Safari uses a desktop-sized viewport and a macOS UA. Once the
  // client detector identifies iOS, keep the iOS install state machine even
  // when the viewport is wider than the desktop breakpoint.
  const mobileClient = client.ios || client.android
  if ((!mobileClient && desktopLayout) || requestedIsDesktop || !mobileVariant) {
    return <DesktopPage data={data} client={client} releaseParam={releaseParam} />
  }

  const release = releaseFor(mobileVariant, releaseParam)
  if (!release) {
    return (
      <div className="state-panel state-panel--error">
        <span className="wordmark">Fenfa</span>
        <h1>暂无可安装版本</h1>
        <p>此平台还没有发布安装包。</p>
      </div>
    )
  }

  const latest = mobileVariant.latest_release || mobileVariant.releases[0] || null
  const pinned = Boolean(releaseParam && releaseParam === release.id && latest && release.id !== latest.id)

  return <MobilePage data={data} variant={mobileVariant} release={release} latest={latest} pinned={pinned} client={client} />
}

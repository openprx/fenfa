import type { AccessMode, ProductInfo, ProductPayload, UdidStatus } from '../types'

interface ApiEnvelope<T> { ok: boolean; data?: T; error?: { code?: string; message?: string; mode?: AccessMode; product?: ProductInfo } }

/** The install page needs a password or a share link before it can load. */
export class AccessRequiredError extends Error {
  constructor(public mode: AccessMode, public product: ProductInfo) { super('需要访问权限') }
}

async function request<T>(url: string, init?: RequestInit, fallback = '服务响应异常', mapErr?: (m?: string) => string): Promise<T> {
  const res = await fetch(url, init)
  let payload: ApiEnvelope<T>
  try { payload = (await res.json()) as ApiEnvelope<T> }
  catch { payload = { ok: false, error: { code: 'INVALID_RESPONSE', message: fallback } } }
  if (payload.error?.code === 'ACCESS_REQUIRED' && payload.error.mode && payload.error.product) {
    throw new AccessRequiredError(payload.error.mode, payload.error.product)
  }
  if (!res.ok || !payload.ok || !payload.data) {
    throw new Error(mapErr ? mapErr(payload.error?.message) : payload.error?.message || fallback)
  }
  return payload.data
}

export const unlockProduct = (key: string, body: { password: string } | { share: string }) =>
  request<{ unlocked: boolean }>(`/api/products/${encodeURIComponent(key)}/unlock`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), cache: 'no-store',
  }, '验证失败，请重试', (m) => (!m ? '验证失败，请重试' : /wrong password/i.test(m) ? '密码不正确' : /share link/i.test(m) ? '链接已失效或已过期' : /not found/i.test(m) ? '产品不存在或尚未公开' : m))

export const fetchProduct = (key: string, signal?: AbortSignal) =>
  request<ProductPayload>(`/api/products/${encodeURIComponent(key)}`, { signal }, '产品不存在或尚未公开', (m) =>
    !m ? '产品不存在或尚未公开' : /not published/i.test(m) ? '产品尚未公开' : /not found/i.test(m) ? '产品不存在或链接已失效' : m,
  )

export function fetchUdidStatus(variantID: string, releaseID: string, nonce: string): Promise<UdidStatus> {
  const p = new URLSearchParams({ variant: variantID })
  if (releaseID) p.set('release', releaseID)
  if (nonce) p.set('nonce', nonce)
  return request<UdidStatus>(`/udid/status?${p.toString()}`, { cache: 'no-store' }, '状态查询失败')
}

export function postEvent(type: string, variantID: string, releaseID: string, extra: Record<string, unknown>) {
  const body = JSON.stringify({ type, variant_id: variantID, release_id: releaseID, extra })
  try {
    if (navigator.sendBeacon) { navigator.sendBeacon('/events', new Blob([body], { type: 'application/json' })); return }
  } catch { /* fallback */ }
  fetch('/events', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body, keepalive: true }).catch(() => {})
}

export function triggerDownload(href: string) {
  const a = document.createElement('a')
  a.href = href; a.rel = 'noopener'; document.body.appendChild(a); a.click(); a.remove()
}

export function lanLink(href: string, ticket: string): string {
  if (!ticket) return href
  const url = new URL(href, window.location.origin)
  url.searchParams.set('lan', ticket)
  return url.href
}

export async function probeLAN(href: string, signal?: AbortSignal): Promise<string> {
  const controller = new AbortController()
  const abort = () => controller.abort()
  signal?.addEventListener('abort', abort, { once: true })
  const timer = window.setTimeout(abort, 2000)
  try {
    const route = new URL(href, window.location.origin)
    if (route.origin !== window.location.origin || signal?.aborted) return ''
    const init = { cache: 'no-store', redirect: 'error', signal: controller.signal } as const
    const candidate = await fetch(lanLink(route.href, 'probe'), init)
    if (candidate.status !== 200) return ''
    const { data } = await candidate.json() as ApiEnvelope<{ url: string; sha256: string; ticket: string }>
    if (!data?.url || !data.sha256 || !data.ticket) return ''
    const response = await fetch(data.url, { ...init, method: 'HEAD', credentials: 'omit', referrerPolicy: 'no-referrer' })
    return response.ok && response.headers.get('X-Fenfa-SHA256') === data.sha256 ? data.ticket : ''
  } catch {
    return ''
  } finally {
    window.clearTimeout(timer)
    signal?.removeEventListener('abort', abort)
  }
}

export function readNonceCookie(): string {
  const m = document.cookie.match(/(?:^|;\s*)udid_nonce=([^;]+)/)
  return m ? decodeURIComponent(m[1]) : ''
}

export async function copyText(value: string): Promise<boolean> {
  try { if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(value); return true } } catch { /* fallback */ }
  try {
    const el = document.createElement('textarea')
    el.value = value; el.style.cssText = 'position:fixed;opacity:0'
    document.body.appendChild(el); el.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(el)
    return ok
  } catch { return false }
}

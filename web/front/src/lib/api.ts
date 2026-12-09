import type { ProductPayload, UdidStatus } from '../types'

interface ApiEnvelope<T> {
  ok: boolean
  data?: T
  error?: { code?: string; message?: string }
}

async function readJSON<T>(response: Response): Promise<ApiEnvelope<T>> {
  try {
    return (await response.json()) as ApiEnvelope<T>
  } catch {
    return { ok: false, error: { code: 'INVALID_RESPONSE', message: '服务响应异常' } }
  }
}

function productErrorMessage(message?: string): string {
  if (!message) return '产品不存在或尚未公开'
  if (/not published/i.test(message)) return '产品尚未公开'
  if (/not found/i.test(message)) return '产品不存在或链接已失效'
  return message
}

export async function fetchProduct(key: string, signal?: AbortSignal): Promise<ProductPayload> {
  const response = await fetch(`/api/products/${encodeURIComponent(key)}`, { signal })
  const payload = await readJSON<ProductPayload>(response)
  if (!response.ok || !payload.ok || !payload.data) {
    throw new Error(productErrorMessage(payload.error?.message))
  }
  return payload.data
}

export async function fetchUdidStatus(variantID: string, releaseID: string, nonce: string): Promise<UdidStatus> {
  const params = new URLSearchParams({ variant: variantID })
  if (releaseID) params.set('release', releaseID)
  if (nonce) params.set('nonce', nonce)
  const response = await fetch(`/udid/status?${params.toString()}`, { cache: 'no-store' })
  const payload = await readJSON<UdidStatus>(response)
  if (!response.ok || !payload.ok || !payload.data) {
    throw new Error(payload.error?.message || '状态查询失败')
  }
  return payload.data
}

export function postEvent(type: string, variantID: string, releaseID: string, extra: Record<string, unknown>) {
  const body = JSON.stringify({ type, variant_id: variantID, release_id: releaseID, extra })
  try {
    if (navigator.sendBeacon) {
      navigator.sendBeacon('/events', new Blob([body], { type: 'application/json' }))
      return
    }
  } catch {
    // fall through to fetch
  }
  fetch('/events', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body,
    keepalive: true,
  }).catch(() => {})
}

export function readNonceCookie(): string {
  const match = document.cookie.match(/(?:^|;\s*)udid_nonce=([^;]+)/)
  return match ? decodeURIComponent(match[1]) : ''
}

export async function copyText(value: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value)
      return true
    }
  } catch {
    // fall through to the legacy path
  }
  try {
    const textarea = document.createElement('textarea')
    textarea.value = value
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(textarea)
    return ok
  } catch {
    return false
  }
}

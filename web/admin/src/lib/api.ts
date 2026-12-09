import type {
  AdminVariant,
  BatchRegisterResult,
  EventItem,
  IOSDevice,
  IOSVariantOption,
  ProductDetail,
  ProductSummary,
  SystemSettings,
  VariantOption,
} from '../types'

const TOKEN_KEY = 'fenfa_admin_token'
export const AUTH_ERROR_EVENT = 'fenfa:auth-error'

export function getToken(): string {
  try {
    return localStorage.getItem(TOKEN_KEY) || ''
  } catch {
    return ''
  }
}

export function setToken(token: string): void {
  try {
    localStorage.setItem(TOKEN_KEY, token)
  } catch {
    // ignore
  }
}

export function clearToken(): void {
  try {
    localStorage.removeItem(TOKEN_KEY)
  } catch {
    // ignore
  }
}

export class ApiError extends Error {
  status: number
  code: string

  constructor(message: string, status: number, code = '') {
    super(message)
    this.status = status
    this.code = code
  }
}

interface Envelope<T> {
  ok: boolean
  data?: T
  error?: { code?: string; message?: string }
}

// The API reports issues in English; keep the admin UI consistently Chinese.
export function translateApiMessage(message?: string, code?: string): string {
  const raw = message || ''
  if (code === 'PARSE_ERROR' || /parse error/i.test(raw)) return '安装包解析失败，请确认文件完整'
  if (code === 'SIGNING_FAILED') return `签名或公证失败，版本未发布。${raw}`
  const known: Array<[RegExp, string]> = [
    [/file extension mismatch/i, '文件类型与平台不匹配'],
    [/invalid archive/i, '安装包文件无效'],
    [/missing app_file/i, '请选择安装包文件'],
    [/missing variant_id/i, '缺少目标平台'],
    [/variant not found/i, '平台不存在'],
    [/product not published/i, '产品尚未公开'],
    [/product not found/i, '产品不存在'],
    [/slug already exists/i, '路径别名已被使用'],
    [/invalid product payload/i, '产品信息不完整'],
    [/invalid variant payload/i, '平台信息不完整'],
    [/primary domain is required/i, '主域名不能为空'],
    [/organization is required/i, '组织名称不能为空'],
    [/settings not found/i, '系统设置不存在'],
    [/Apple API credentials not configured/i, 'Apple API 凭据尚未配置'],
    [/Apple API not configured/i, 'Apple API 尚未配置'],
    [/Failed to create client/i, 'Apple 凭据无效'],
    [/network/i, '网络连接失败，请稍后重试'],
  ]
  for (const [pattern, text] of known) {
    if (pattern.test(raw)) return text
  }
  return raw || '请求失败'
}

async function parseEnvelope<T>(response: Response): Promise<Envelope<T>> {
  try {
    return (await response.json()) as Envelope<T>
  } catch {
    return { ok: false, error: { code: 'INVALID_RESPONSE', message: '服务响应异常' } }
  }
}

function authFailed(response: Response) {
  if (response.status === 401 || response.status === 403) {
    window.dispatchEvent(new Event(AUTH_ERROR_EVENT))
  }
}

async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('X-Auth-Token', getToken())
  if (init.body && !(init.body instanceof FormData)) headers.set('Content-Type', 'application/json')

  let response: Response
  try {
    response = await fetch(path, { ...init, headers })
  } catch {
    throw new ApiError('网络连接失败，请稍后重试', 0, 'NETWORK')
  }
  const payload = await parseEnvelope<T>(response)
  if (!response.ok || !payload.ok) {
    authFailed(response)
    throw new ApiError(translateApiMessage(payload.error?.message, payload.error?.code), response.status, payload.error?.code)
  }
  return payload.data as T
}

export async function verifyToken(token: string): Promise<{ items: ProductSummary[]; total: number }> {
  let response: Response
  try {
    response = await fetch('/admin/api/products?limit=1', {
      headers: { 'X-Auth-Token': token },
    })
  } catch {
    throw new ApiError('网络连接失败，请稍后重试', 0, 'NETWORK')
  }
  const payload = await parseEnvelope<{ items: ProductSummary[]; total: number }>(response)
  if (!response.ok || !payload.ok) {
    throw new ApiError(
      response.status === 403 ? 'Token 无效' : translateApiMessage(payload.error?.message, payload.error?.code),
      response.status,
    )
  }
  return payload.data as { items: ProductSummary[]; total: number }
}

export async function listProducts(): Promise<ProductSummary[]> {
  const data = await api<{ items: ProductSummary[]; total: number }>('/admin/api/products?limit=500')
  return data.items || []
}

export function getProduct(id: string): Promise<ProductDetail> {
  return api<ProductDetail>(`/admin/api/products/${encodeURIComponent(id)}`)
}

export function createProduct(input: { name: string; slug?: string; description?: string; published?: boolean }): Promise<{ product: ProductDetail['product'] }> {
  return api(`/admin/api/products`, { method: 'POST', body: JSON.stringify(input) })
}

export function updateProduct(
  id: string,
  input: Partial<{ name: string; slug: string; description: string; published: boolean }>,
): Promise<{ product: ProductDetail['product'] }> {
  return api(`/admin/api/products/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(input) })
}

export function deleteProduct(id: string): Promise<void> {
  return api(`/admin/api/products/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export function createVariant(
  productID: string,
  input: Partial<AdminVariant> & { platform: string },
): Promise<{ variant: AdminVariant }> {
  return api(`/admin/api/products/${encodeURIComponent(productID)}/variants`, {
    method: 'POST',
    body: JSON.stringify(input),
  })
}

export function updateVariant(id: string, input: Partial<AdminVariant>): Promise<{ variant: AdminVariant }> {
  return api(`/admin/api/variants/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(input) })
}

export function deleteVariant(id: string): Promise<void> {
  return api(`/admin/api/variants/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export function deleteRelease(id: string): Promise<void> {
  return api(`/admin/api/releases/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export interface ParseResult {
  app_name?: string
  bundle_id?: string
  package_name?: string
  version?: string
  version_name?: string
  build?: string | number
  version_code?: number
  min_os?: string
  platform?: string
}

export async function parseApp(file: File): Promise<ParseResult> {
  const form = new FormData()
  form.append('app_file', file)
  return api<ParseResult>('/admin/api/parse-app', { method: 'POST', body: form })
}

export interface UploadResponse {
  app: { id: string; name: string; platform: string; bundle_id: string; product_id: string; variant_id: string }
  release: { id: string; version: string; build: number; created_at: string }
  urls: { page: string; release_page: string; download: string; ios_manifest?: string; ios_install?: string }
}

export function uploadRelease(form: FormData, onProgress: (percent: number) => void): Promise<UploadResponse> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest()
    request.open('POST', '/smart-upload')
    request.setRequestHeader('X-Auth-Token', getToken())
    request.upload.onprogress = (event) => {
      if (event.lengthComputable) onProgress(Math.round((event.loaded / event.total) * 100))
    }
    request.onload = () => {
      let payload: Envelope<UploadResponse> = { ok: false }
      try {
        payload = JSON.parse(request.responseText) as Envelope<UploadResponse>
      } catch {
        // ignore invalid JSON
      }
      if (request.status === 401 || request.status === 403) {
        window.dispatchEvent(new Event(AUTH_ERROR_EVENT))
      }
      if (request.status >= 200 && request.status < 300 && payload.ok && payload.data) {
        onProgress(100)
        resolve(payload.data)
      } else {
        reject(new ApiError(translateApiMessage(payload.error?.message, payload.error?.code), request.status, payload.error?.code))
      }
    }
    request.onerror = () => reject(new ApiError('上传中断，请重试', 0, 'NETWORK'))
    request.send(form)
  })
}

export async function listIOSDevices(params: {
  q?: string
  variantID?: string
  limit?: number
}): Promise<{ items: IOSDevice[]; total: number }> {
  const query = new URLSearchParams()
  if (params.q) query.set('q', params.q)
  if (params.variantID) query.set('variant_id', params.variantID)
  query.set('limit', String(params.limit || 300))
  return api(`/admin/api/ios_devices?${query.toString()}`)
}

export async function listIOSVariants(): Promise<IOSVariantOption[]> {
  const data = await api<{ items: IOSVariantOption[] }>('/admin/api/ios_variants')
  return data.items || []
}

export function renameIOSDevice(id: string, device_name: string): Promise<{ device_name: string }> {
  return api(`/admin/api/ios_devices/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify({ device_name }),
  })
}

export async function listVariants(): Promise<VariantOption[]> {
  const data = await api<{ items: VariantOption[] }>('/admin/api/variants')
  return data.items || []
}

export function registerDeviceToApple(id: string): Promise<{ message?: string; apple_device_id?: string }> {
  return api(`/admin/api/devices/${encodeURIComponent(id)}/register-apple`, { method: 'POST' })
}

export function registerDevicesBatch(ids: string[]): Promise<{
  success_count: number
  fail_count: number
  results: BatchRegisterResult[]
}> {
  return api('/admin/api/devices/register-apple', {
    method: 'POST',
    body: JSON.stringify({ device_ids: ids }),
  })
}

export interface EventFilters {
  type?: string
  variantID?: string
  limit?: number
  offset?: number
  from?: string
  to?: string
}

export async function listEvents(filters: EventFilters = {}): Promise<{ items: EventItem[]; total: number }> {
  const query = new URLSearchParams()
  if (filters.type) query.set('type', filters.type)
  if (filters.variantID) query.set('variant_id', filters.variantID)
  if (filters.from) query.set('from', filters.from)
  if (filters.to) query.set('to', filters.to)
  query.set('limit', String(filters.limit || 200))
  if (filters.offset) query.set('offset', String(filters.offset))
  return api(`/admin/api/events?${query.toString()}`)
}

export function getSettings(): Promise<SystemSettings> {
  return api<SystemSettings>('/admin/api/settings')
}

export function updateSettings(input: Record<string, unknown>): Promise<SystemSettings> {
  return api<SystemSettings>('/admin/api/settings', { method: 'PUT', body: JSON.stringify(input) })
}

export interface AppleStatus {
  configured: boolean
  connected: boolean
  message: string
}

export function getAppleStatus(): Promise<AppleStatus> {
  return api<AppleStatus>('/admin/api/apple/status')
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

export async function downloadWithToken(path: string, filename: string): Promise<void> {
  const response = await fetch(path, { headers: { 'X-Auth-Token': getToken() } })
  if (!response.ok) {
    authFailed(response)
    throw new ApiError('导出失败', response.status)
  }
  const blob = await response.blob()
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = filename
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  URL.revokeObjectURL(url)
}

import type { AccessMode, AccessToken, AdminRelease, AdminVariant, BackupResult, BatchRegisterResult, EventItem, IOSDevice, IOSVariantOption, ProductDetail, ProductSummary, ProductWebhook, ReleaseUpdateInput, ShareLink, SigningSecret, SystemSettings, VariantOption, VariantSigning, WebhookKind, WhoAmI } from '../types'

const TOKEN_KEY = 'fenfa_admin_token'
export const AUTH_ERROR_EVENT = 'fenfa:auth-error'
const enc = encodeURIComponent

export const getToken = (): string => { try { return localStorage.getItem(TOKEN_KEY) || '' } catch { return '' } }
export const setToken = (t: string): void => { try { localStorage.setItem(TOKEN_KEY, t) } catch {} }
export const clearToken = (): void => { try { localStorage.removeItem(TOKEN_KEY) } catch {} }

export class ApiError extends Error {
  constructor(message: string, public status: number, public code = '') { super(message) }
}

interface Envelope<T> { ok: boolean; data?: T; error?: { code?: string; message?: string } }

const ERR_MAP: Array<[RegExp, string]> = [
  [/file extension mismatch/i, '文件类型与平台不匹配'], [/invalid archive/i, '安装包文件无效'],
  [/missing app_file/i, '请选择安装包文件'], [/missing variant_id/i, '缺少目标平台'],
  [/variant not found/i, '平台不存在'], [/product not published/i, '产品尚未公开'],
  [/product not found/i, '产品不存在'], [/slug already exists/i, '路径别名已被使用'],
  [/invalid product payload/i, '产品信息不完整'], [/invalid variant payload/i, '平台信息不完整'],
  [/primary domain is required/i, '主域名不能为空'], [/organization is required/i, '组织名称不能为空'],
  [/settings not found/i, '系统设置不存在'], [/Apple API credentials not configured/i, 'Apple API 凭据尚未配置'],
  [/Apple API not configured/i, 'Apple API 尚未配置'], [/Failed to create client/i, 'Apple 凭据无效'],
  [/webhook url is required/i, '请填写 Webhook 地址'], [/webhook url must be/i, 'Webhook 地址须以 http:// 或 https:// 开头'],
  [/webhook not configured/i, '尚未配置更新通知'],
  [/identifier must be the bundle ID/i, 'Bundle ID 或包名格式不正确'], [/Android signing requires key_alias/i, '请填写密钥别名'],
  [/unsupported signing secret/i, '不支持的签名文件'],
  [/password access requires a password/i, '请设置访问密码'], [/password must be at most/i, '访问密码不能超过 128 个字符'],
  [/days must be/i, '有效期须为 1 至 365 天，备注不超过 128 个字符'], [/share link not found/i, '分享链接不存在'],
  [/backups need S3/i, '备份需要先填写完整的 S3 / R2 凭据'], [/backup is already running/i, '已有备份正在进行，请稍后再试'],
  [/backup_interval_hours must be/i, '备份间隔须为 1 至 168 小时'], [/backup_keep must be/i, '保留份数须为 1 至 365'],
  [/retain_releases must be/i, '保留版本数须为 0 至 1000'],
  [/network/i, '网络连接失败，请稍后重试'],
]

export function translateApiMessage(message?: string, code?: string): string {
  const raw = message || ''
  if (code === 'PARSE_ERROR' || /parse error/i.test(raw)) return '安装包解析失败，请确认文件完整'
  if (code === 'SIGNING_FAILED') return `签名或公证失败，版本未发布。${raw}`
  if (code === 'NOT_NOTARIZED') return '只接受已公证的 macOS 安装包，版本未发布。请用 Developer ID 给 dmg / pkg / App 本身签名，提交公证并装订（xcrun notarytool submit --wait，再 xcrun stapler staple）后重新上传，或在后台为这个平台开启自动签名公证。如果确认已公证，可能是暂时连不上 Apple，请重试。'
  if (code === 'WEBHOOK_FAILED') return `测试消息发送失败：${raw}`
  if (code === 'SECRET_KEY_MISSING') return '服务器没有设置 FENFA_SECRET_KEY，无法保存签名材料'
  if (code === 'IDENTITY_EXISTS') return '已经有 iOS 分发证书，请先删除再添加'
  if (code === 'APPLE_NOT_CONFIGURED') return '请先在「系统设置」里配置 Apple Developer API'
  if (code === 'APPLE') return `Apple 拒绝了请求：${raw}`
  if (code === 'TOO_LARGE') return '文件过大，签名文件不能超过 2 MB'
  if (code === 'BACKUP_FAILED') return `备份失败：${raw}`
  return ERR_MAP.find(([p]) => p.test(raw))?.[1] || raw || '请求失败'
}

const authFailed = (status: number) => { if (status === 401 || status === 403) window.dispatchEvent(new Event(AUTH_ERROR_EVENT)) }

async function api<T>(path: string, init: RequestInit = {}, tokenOverride?: string): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('X-Auth-Token', tokenOverride ?? getToken())
  if (init.body && !(init.body instanceof FormData)) headers.set('Content-Type', 'application/json')
  let res: Response
  try { res = await fetch(path, { ...init, headers }) } catch { throw new ApiError('网络连接失败，请稍后重试', 0, 'NETWORK') }
  let payload: Envelope<T>
  try { payload = (await res.json()) as Envelope<T> } catch { payload = { ok: false, error: { code: 'INVALID_RESPONSE', message: '服务响应异常' } } }
  if (!res.ok || !payload.ok) {
    if (tokenOverride === undefined) authFailed(res.status)
    const msg = tokenOverride !== undefined && res.status === 403 ? 'Token 无效' : translateApiMessage(payload.error?.message, payload.error?.code)
    throw new ApiError(msg, res.status, payload.error?.code)
  }
  return payload.data as T
}

const jsonReq = <T>(path: string, method: string, body?: unknown) =>
  api<T>(path, { method, ...(body !== undefined ? { body: JSON.stringify(body) } : {}) })

export const verifyToken = (token: string) => api<{ items: ProductSummary[]; total: number }>('/admin/api/products?limit=1', {}, token)
export const listProducts = async (): Promise<ProductSummary[]> => (await api<{ items: ProductSummary[]; total: number }>('/admin/api/products?limit=500')).items || []
export const getProduct = (id: string) => api<ProductDetail>(`/admin/api/products/${enc(id)}`)
export const createProduct = (input: { name: string; slug?: string; description?: string; published?: boolean }) => jsonReq<{ product: ProductDetail['product'] }>('/admin/api/products', 'POST', input)
export const updateProduct = (id: string, input: Partial<{ name: string; slug: string; description: string; published: boolean; retain_releases: number; access_mode: AccessMode; password: string }>) => jsonReq<{ product: ProductDetail['product'] }>(`/admin/api/products/${enc(id)}`, 'PUT', input)
export const deleteProduct = (id: string) => jsonReq<void>(`/admin/api/products/${enc(id)}`, 'DELETE')
export const createVariant = (pid: string, input: Partial<AdminVariant> & { platform: string }) => jsonReq<{ variant: AdminVariant }>(`/admin/api/products/${enc(pid)}/variants`, 'POST', input)
export const updateVariant = (id: string, input: Partial<AdminVariant>) => jsonReq<{ variant: AdminVariant }>(`/admin/api/variants/${enc(id)}`, 'PUT', input)
export const deleteVariant = (id: string) => jsonReq<void>(`/admin/api/variants/${enc(id)}`, 'DELETE')
export const updateRelease = (id: string, input: ReleaseUpdateInput) => jsonReq<{ release: AdminRelease }>(`/admin/api/releases/${enc(id)}`, 'PUT', input)
export const deleteRelease = (id: string) => jsonReq<void>(`/admin/api/releases/${enc(id)}`, 'DELETE')
export const getProductWebhook = (pid: string) => api<ProductWebhook>(`/admin/api/products/${enc(pid)}/webhook`)
export const saveProductWebhook = (pid: string, input: { kind: WebhookKind; url?: string; secret?: string }) => jsonReq<ProductWebhook>(`/admin/api/products/${enc(pid)}/webhook`, 'PUT', input)
export const deleteProductWebhook = (pid: string) => jsonReq<ProductWebhook>(`/admin/api/products/${enc(pid)}/webhook`, 'DELETE')
export const listShareLinks = async (pid: string): Promise<ShareLink[]> => (await api<{ items: ShareLink[] }>(`/admin/api/products/${enc(pid)}/share-links`)).items || []
export const createShareLink = (pid: string, input: { days: number; label?: string }) => jsonReq<{ link: ShareLink }>(`/admin/api/products/${enc(pid)}/share-links`, 'POST', input)
export const deleteShareLink = (pid: string, id: string) => jsonReq<void>(`/admin/api/products/${enc(pid)}/share-links/${enc(id)}`, 'DELETE')
export const testProductWebhook = (pid: string) => jsonReq<{ sent: boolean }>(`/admin/api/products/${enc(pid)}/webhook/test`, 'POST')

export interface ParseResult { app_name?: string; bundle_id?: string; package_name?: string; version?: string; version_name?: string; build?: string | number; version_code?: number; min_os?: string; platform?: string }
// File uploads go to the upload domain from system settings when one is set.
async function uploadBase(): Promise<string> {
  const d = ((await api<{ upload_domain?: string }>('/admin/api/upload-config')).upload_domain || '').trim().replace(/\/+$/, '')
  return !d || /^https?:\/\//i.test(d) ? d : `https://${d}`
}

export async function parseApp(file: File): Promise<ParseResult> {
  const form = new FormData()
  form.append('app_file', file)
  return api<ParseResult>(`${await uploadBase()}/admin/api/parse-app`, { method: 'POST', body: form })
}

export interface UploadResponse {
  app: { id: string; name: string; platform: string; bundle_id: string; product_id: string; variant_id: string }
  release: { id: string; version: string; build: number; created_at: string }
  urls: { page: string; release_page: string; download: string; ios_manifest?: string; ios_install?: string }
}

export async function uploadRelease(form: FormData, onProgress: (percent: number) => void): Promise<UploadResponse> {
  const base = await uploadBase()
  return new Promise((resolve, reject) => {
    const req = new XMLHttpRequest()
    req.open('POST', `${base}/smart-upload`)
    req.setRequestHeader('X-Auth-Token', getToken())
    req.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(Math.round((e.loaded / e.total) * 100)) }
    req.onload = () => {
      let payload: Envelope<UploadResponse> = { ok: false }
      try { payload = JSON.parse(req.responseText) as Envelope<UploadResponse> } catch {}
      authFailed(req.status)
      if (req.status >= 200 && req.status < 300 && payload.ok && payload.data) { onProgress(100); resolve(payload.data) }
      else reject(new ApiError(translateApiMessage(payload.error?.message, payload.error?.code), req.status, payload.error?.code))
    }
    req.onerror = () => reject(new ApiError('上传中断，请重试', 0, 'NETWORK'))
    req.send(form)
  })
}

export const listIOSDevices = (p: { q?: string; variantID?: string; limit?: number }) => {
  const q = new URLSearchParams({ limit: String(p.limit || 300) })
  if (p.q) q.set('q', p.q)
  if (p.variantID) q.set('variant_id', p.variantID)
  return api<{ items: IOSDevice[]; total: number }>(`/admin/api/ios_devices?${q}`)
}
export const listIOSVariants = async (): Promise<IOSVariantOption[]> => (await api<{ items: IOSVariantOption[] }>('/admin/api/ios_variants')).items || []
export const renameIOSDevice = (id: string, device_name: string) => jsonReq<{ device_name: string }>(`/admin/api/ios_devices/${enc(id)}`, 'PATCH', { device_name })
export const listVariants = async (): Promise<VariantOption[]> => (await api<{ items: VariantOption[] }>('/admin/api/variants')).items || []
export const registerDeviceToApple = (id: string) => jsonReq<{ message?: string; apple_device_id?: string; resigning?: number }>(`/admin/api/devices/${enc(id)}/register-apple`, 'POST')
export const registerDevicesBatch = (ids: string[]) => jsonReq<{ success_count: number; fail_count: number; results: BatchRegisterResult[]; resigning?: number }>('/admin/api/devices/register-apple', 'POST', { device_ids: ids })

export interface EventFilters { type?: string; variantID?: string; limit?: number; offset?: number; from?: string; to?: string }
export const listEvents = (f: EventFilters = {}) => {
  const q = new URLSearchParams({ limit: String(f.limit || 200) })
  if (f.type) q.set('type', f.type)
  if (f.variantID) q.set('variant_id', f.variantID)
  if (f.from) q.set('from', f.from)
  if (f.to) q.set('to', f.to)
  if (f.offset) q.set('offset', String(f.offset))
  return api<{ items: EventItem[]; total: number }>(`/admin/api/events?${q}`)
}

export const whoAmI = () => api<WhoAmI>('/api/whoami')
export const listTokens = async (): Promise<AccessToken[]> => (await api<{ items: AccessToken[] }>('/admin/api/tokens')).items || []
export const createToken = (input: { name: string; product_ids: string[] }) => jsonReq<{ token: AccessToken }>('/admin/api/tokens', 'POST', input)
export const updateToken = (id: string, input: { name?: string; product_ids?: string[] }) => jsonReq<{ token: AccessToken }>(`/admin/api/tokens/${enc(id)}`, 'PUT', input)
export const rotateToken = (id: string) => jsonReq<{ token: AccessToken }>(`/admin/api/tokens/${enc(id)}/rotate`, 'POST')
export const getTokenSecret = async (id: string): Promise<string> => (await api<{ token: string }>(`/admin/api/tokens/${enc(id)}/secret`)).token
export const deleteToken = (id: string) => jsonReq<void>(`/admin/api/tokens/${enc(id)}`, 'DELETE')

export const listSigningSecrets = () => api<{ items: SigningSecret[]; secret_key_configured: boolean }>('/admin/api/signing/secrets')
/** Stores a signing file, or a short text value such as a password, encrypted on the server. */
export function putSigningSecret(scope: string, name: string, content: File | string) {
  const form = new FormData()
  form.append('scope', scope); form.append('name', name)
  if (typeof content === 'string') form.append('value', content); else form.append('file', content)
  return api<SigningSecret>('/admin/api/signing/secrets', { method: 'PUT', body: form })
}
export const deleteSigningSecret = (scope: string, name: string) => jsonReq<{ deleted: boolean }>(`/admin/api/signing/secrets?${new URLSearchParams({ scope, name })}`, 'DELETE')
export const createIOSCertificate = () => jsonReq<{ certificate_id: string; serial_number: string; expires_at: string }>('/admin/api/signing/ios-certificate', 'POST')
export const getVariantSigning = (id: string) => api<VariantSigning>(`/admin/api/variants/${enc(id)}/signing`)
export const saveVariantSigning = (id: string, input: { identifier: string; key_alias: string }) => jsonReq<VariantSigning>(`/admin/api/variants/${enc(id)}/signing`, 'PUT', input)
export const disableVariantSigning = (id: string) => jsonReq<{ enabled: boolean }>(`/admin/api/variants/${enc(id)}/signing`, 'DELETE')

export const getSettings = () => api<SystemSettings>('/admin/api/settings')
export const updateSettings = (input: Record<string, unknown>) => jsonReq<SystemSettings>('/admin/api/settings', 'PUT', input)
export const runBackup = () => jsonReq<BackupResult>('/admin/api/backup/run', 'POST')
export interface AppleStatus { configured: boolean; connected: boolean; message: string }
export const getAppleStatus = () => api<AppleStatus>('/admin/api/apple/status')

export async function copyText(value: string): Promise<boolean> {
  try { if (navigator.clipboard?.writeText) { await navigator.clipboard.writeText(value); return true } } catch {}
  try {
    const ta = Object.assign(document.createElement('textarea'), { value })
    ta.style.cssText = 'position:fixed;opacity:0'
    document.body.appendChild(ta); ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    return ok
  } catch { return false }
}

export async function downloadWithToken(path: string, filename: string): Promise<void> {
  const res = await fetch(path, { headers: { 'X-Auth-Token': getToken() } })
  if (!res.ok) { authFailed(res.status); throw new ApiError('导出失败', res.status) }
  const url = URL.createObjectURL(await res.blob())
  const a = Object.assign(document.createElement('a'), { href: url, download: filename })
  document.body.appendChild(a); a.click(); a.remove()
  URL.revokeObjectURL(url)
}

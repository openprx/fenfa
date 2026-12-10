import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent } from 'react'
import { Icon } from '../components/Icon'
import { Field, Modal, useFeedback } from '../components/Feedback'
import {
  copyText, createShareLink, createVariant, deleteProduct, deleteProductWebhook, deleteRelease, deleteShareLink, deleteVariant, getProduct, getProductWebhook,
  getVariantSigning, listShareLinks, parseApp, saveProductWebhook, testProductWebhook, updateProduct, updateVariant, uploadRelease, type UploadResponse,
} from '../lib/api'
import { firstLine, formatBytes, formatDateTime, isProfileExpired, joinClasses, platformLabel, releaseLabel } from '../lib/format'
import { navigate } from '../lib/router'
import { canSignPlatform, SigningModal } from './Signing'
import type { AccessMode, AdminVariant, Platform, ProductDetail, ProductWebhook, ShareLink, WebhookKind } from '../types'

const PLATFORMS: Platform[] = ['ios', 'android', 'macos', 'windows', 'linux']
const PLATFORM_DEFAULTS: Record<Platform, { arch: string; installer: string; minOS: string; accept: string }> = {
  ios: { arch: 'arm64', installer: 'ipa', minOS: '17.0', accept: '.ipa' }, android: { arch: 'arm64', installer: 'apk', minOS: '12', accept: '.apk' },
  macos: { arch: 'arm64', installer: 'dmg', minOS: '14.0', accept: '.dmg,.pkg,.zip' }, windows: { arch: 'x64', installer: 'msi', minOS: '11', accept: '.exe,.msi,.zip' },
  linux: { arch: 'x64', installer: 'deb', minOS: '', accept: '.deb,.rpm,.AppImage,.tar.gz,.zip' },
}
const variantLabel = (v: AdminVariant) => [v.arch, v.installer_type ? `.${v.installer_type}` : '', v.min_os ? `${platformLabel(v.platform)} ${v.min_os}+` : ''].filter(Boolean).join(' · ')
const variantOptLabel = (v: AdminVariant) => `${v.arch ? `${v.arch} · ` : ''}${v.installer_type ? `.${v.installer_type}` : platformLabel(v.platform)}`

export function WorkbenchPage({ productID, isAdmin, onChanged }: { productID: string; isAdmin: boolean; onChanged: () => void }) {
  const { notify, confirm } = useFeedback()
  const [detail, setDetail] = useState<ProductDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [activePlatform, setActivePlatform] = useState<Platform>('ios')
  const [activeVariantID, setActiveVariantID] = useState('')
  const [publishing, setPublishing] = useState(false)
  const [modal, setModal] = useState<null | { kind: 'product' } | { kind: 'webhook' } | { kind: 'access' } | { kind: 'variant'; variant: AdminVariant | null } | { kind: 'signing'; variant: AdminVariant }>(null)
  const [copied, setCopied] = useState(false)
  const [savingState, setSavingState] = useState(false)

  const load = useCallback(async () => {
    setLoading(true); setError('')
    try { setDetail(await getProduct(productID)) } catch (e) { setError(e instanceof Error ? e.message : '加载失败') } finally { setLoading(false) }
  }, [productID])
  useEffect(() => { void load() }, [load])
  useEffect(() => { if (!copied) return; const t = window.setTimeout(() => setCopied(false), 2400); return () => window.clearTimeout(t) }, [copied])

  const groups = useMemo(() => {
    const m = new Map<Platform, AdminVariant[]>()
    for (const v of detail?.variants || []) m.set(v.platform, [...(m.get(v.platform) || []), v])
    return [...m.entries()]
  }, [detail])
  useEffect(() => { if (groups.length && !groups.some(([p]) => p === activePlatform)) setActivePlatform(groups[0][0]) }, [groups, activePlatform])
  const activeVariants = useMemo(() => groups.find(([p]) => p === activePlatform)?.[1] || [], [groups, activePlatform])
  useEffect(() => {
    if (!activeVariants.length) setActiveVariantID('')
    else if (!activeVariants.some((v) => v.id === activeVariantID)) setActiveVariantID(activeVariants[0].id)
  }, [activeVariants, activeVariantID])

  const activeVariant = activeVariants.find((v) => v.id === activeVariantID) || activeVariants[0] || null
  // Signing endpoints are admin-only; personal tokens never see the signing entry.
  const canSign = isAdmin && Boolean(activeVariant && canSignPlatform(activeVariant.platform))
  const [signingOn, setSigningOn] = useState<Record<string, boolean>>({})
  useEffect(() => {
    if (!canSign || !activeVariant) return
    const id = activeVariant.id
    getVariantSigning(id).then((r) => setSigningOn((cur) => ({ ...cur, [id]: r.enabled }))).catch(() => undefined)
  }, [canSign, activeVariant])
  const releaseRows = useMemo(() => activeVariants.flatMap((variant) => variant.releases.map((release) => ({ release, variant }))).sort((a, b) => Date.parse(b.release.created_at) - Date.parse(a.release.created_at)), [activeVariants])
  const product = detail?.product

  async function runAction(fn: () => Promise<void>, okMsg: string, failMsg = '操作失败', reload = true) {
    try { await fn(); if (reload) { await load(); onChanged() }; notify(okMsg, 'success') } catch (e) { notify(e instanceof Error ? e.message : failMsg, 'danger') }
  }
  async function confirmRemove(title: string, message: string, confirmText: string, fn: () => Promise<void>, okMsg: string, after?: () => void) {
    if (await confirm({ title, message, confirmText, danger: true })) await runAction(async () => { await fn(); after?.() }, okMsg, '删除失败', !after)
  }

  if (loading && !detail) return <p className="empty-line">正在加载产品…</p>
  if (error && !detail) return <div className="empty-block"><p>{error}</p><button type="button" className="btn btn--soft" onClick={() => navigate('/products')}>返回产品库</button></div>
  if (!detail || !product) return null

  return (
    <>
      <a className="back-link" href="#/products"><Icon name="back" size={15} />返回产品库</a>
      <div className="wb-head">
        <div className="wb-identity">
          <span className="prod-icon prod-icon--lg" style={{ color: '#ffffff' }}>{product.icon_url ? <img src={product.icon_url} alt={product.name} /> : <span>{product.name.slice(0, 1).toUpperCase()}</span>}</span>
          <div>
            <h1 className="page-title">{product.name}</h1>
            <p className="wb-slug">/products/{product.slug}<span className={joinClasses('state-text', product.published ? 'state-text--on' : 'state-text--off')}>{product.published ? '已公开' : '未公开'}</span>
              {detail.usage ? <span>占用 {formatBytes(detail.usage.size_bytes) || '0 B'} · {detail.usage.release_count} 个版本{product.retain_releases ? ` · 每个平台保留最近 ${product.retain_releases} 个` : ''}</span> : null}</p>
          </div>
        </div>
        <div className="wb-actions">
          <button type="button" className="btn btn--soft" onClick={async () => { if (await copyText(`${window.location.origin}/products/${product.slug}`)) setCopied(true); else notify('复制失败，请手动复制', 'danger') }}><Icon name="copy" size={15} />{copied ? '已复制链接' : '复制安装链接'}</button>
          {publishing ? <button type="button" className="btn btn--ghost" onClick={() => setPublishing(false)}>返回列表</button> : <button type="button" className="btn btn--primary" onClick={() => setPublishing(true)} disabled={!activeVariant}>发布新版本</button>}
        </div>
      </div>
      <div className="wb-manage">
        <button type="button" className="text-btn" onClick={() => setModal({ kind: 'product' })}>编辑产品</button><span className="dot-sep" aria-hidden="true" />
        <button type="button" className="text-btn" disabled={savingState} onClick={async () => { setSavingState(true); await runAction(() => updateProduct(product.id, { published: !product.published }).then(() => {}), product.published ? '产品已下架' : '产品已公开'); setSavingState(false) }}>{product.published ? '下架产品' : '公开产品'}</button><span className="dot-sep" aria-hidden="true" />
        <button type="button" className="text-btn" onClick={() => setModal({ kind: 'webhook' })}>更新通知</button><span className="dot-sep" aria-hidden="true" />
        <button type="button" className="text-btn" onClick={() => setModal({ kind: 'access' })}>访问控制 · {ACCESS_LABELS[product.access_mode || 'public']}</button><span className="dot-sep" aria-hidden="true" />
        <button type="button" className="text-btn text-btn--danger" onClick={() => confirmRemove('删除产品', `将永久删除「${product.name}」及其全部平台、版本与安装包文件，此操作不可撤销。`, '删除产品', () => deleteProduct(product.id).then(() => {}), '产品已删除', () => { onChanged(); navigate('/products') })}>删除产品</button>
      </div>
      {groups.length === 0 ? (
        <div className="empty-block"><p>还没有添加平台。</p><button type="button" className="btn btn--primary" onClick={() => setModal({ kind: 'variant', variant: null })}>添加平台</button></div>
      ) : (
        <>
          <div className="wb-platform-bar">
            <div className="seg" role="tablist" aria-label="选择平台">{groups.map(([p]) => <button key={p} type="button" role="tab" className={joinClasses('seg-btn', activePlatform === p && 'seg-btn--on')} onClick={() => setActivePlatform(p)}>{platformLabel(p)}</button>)}</div>
            <div className="wb-platform-tools"><button type="button" className="text-btn" onClick={() => setModal({ kind: 'variant', variant: null })}><Icon name="plus" size={14} />添加平台</button></div>
          </div>
          {activeVariant ? (
            <div className="wb-variant-line">
              {activeVariants.length > 1 ? <select className="input input--compact" value={activeVariant.id} onChange={(e) => setActiveVariantID(e.target.value)} aria-label="选择安装包架构">{activeVariants.map((v) => <option key={v.id} value={v.id}>{variantOptLabel(v)}</option>)}</select>
                : <span className="variant-chip">{variantLabel(activeVariant) || platformLabel(activeVariant.platform)}</span>}
              <span className={joinClasses('state-text', activeVariant.published ? 'state-text--on' : 'state-text--off')}>{activeVariant.published ? '已上架' : '已下架'}</span>
              <span className="wb-variant-actions">
                <button type="button" className="text-btn" onClick={() => setModal({ kind: 'variant', variant: activeVariant })}>编辑</button><span className="dot-sep" aria-hidden="true" />
                {canSign ? <><button type="button" className="text-btn" onClick={() => setModal({ kind: 'signing', variant: activeVariant })}>{signingOn[activeVariant.id] ? '签名 · 已开启' : '签名'}</button><span className="dot-sep" aria-hidden="true" /></> : null}
                <button type="button" className="text-btn" onClick={() => runAction(() => updateVariant(activeVariant.id, { published: !activeVariant.published }).then(() => {}), activeVariant.published ? '平台已下架' : '平台已上架')}>{activeVariant.published ? '下架' : '上架'}</button><span className="dot-sep" aria-hidden="true" />
                <button type="button" className="text-btn text-btn--danger" onClick={() => confirmRemove('删除平台', `将删除 ${platformLabel(activeVariant.platform)}${activeVariant.arch ? `（${activeVariant.arch}）` : ''} 及其全部版本与安装包文件。`, '删除平台', () => deleteVariant(activeVariant.id).then(() => {}), '平台已删除')}>删除</button>
              </span>
            </div>
          ) : null}
          {publishing && activeVariant ? (
            <PublishPanel key={`${activeVariant.id}-${publishing}`} product={product} variants={activeVariants} initialVariant={activeVariant} onCancel={() => setPublishing(false)} onPublished={async () => { await load(); onChanged() }} />
          ) : (
            <div className="version-list">
              {releaseRows.length === 0 ? <p className="empty-line">此平台还没有版本。</p> : releaseRows.map(({ release, variant }) => (
                <div className="version-row" key={release.id}>
                  <div className="version-main">
                    <span className="version-title">{releaseLabel(release.version, release.build)}{activeVariants.length > 1 && variant.arch ? <span className="version-arch">{variant.arch}</span> : null}</span>
                    <span className="version-note">{firstLine(release.changelog) || release.file_name || '—'}</span>
                  </div>
                  <div className="version-tail">
                    {isProfileExpired(release.provisioning_profile) ? <span className="text-danger version-flag">已过期</span> : null}
                    <span>{release.download_count || 0} 次下载</span>
                    <time dateTime={release.created_at}>{formatDateTime(release.created_at)}</time>
                    <button type="button" className="text-btn text-btn--danger" onClick={() => confirmRemove('删除版本', `将删除 ${releaseLabel(release.version, release.build)} 及其安装包文件。`, '删除版本', () => deleteRelease(release.id).then(() => {}), '版本已删除')}>删除</button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </>
      )}
      {modal?.kind === 'product' ? <EditProductModal product={product} onClose={() => setModal(null)} onSaved={async () => { setModal(null); await load(); onChanged() }} />
        : modal?.kind === 'webhook' ? <WebhookModal productID={product.id} onClose={() => setModal(null)} />
        : modal?.kind === 'signing' ? <SigningModal variant={modal.variant} onClose={() => setModal(null)} onChanged={(on) => setSigningOn((cur) => ({ ...cur, [modal.variant.id]: on }))} />
        : modal?.kind === 'access' ? <AccessModal product={product} onClose={() => setModal(null)} onSaved={async () => { await load(); onChanged() }} />
        : modal?.kind === 'variant' ? <VariantModal productID={product.id} platform={modal.variant?.platform || activePlatform} variant={modal.variant} onClose={() => setModal(null)} onSaved={async (v) => { setModal(null); setActivePlatform(v.platform); setActiveVariantID(v.id); await load(); onChanged() }} /> : null}
    </>
  )
}

function EditProductModal({ product, onClose, onSaved }: { product: ProductDetail['product']; onClose: () => void; onSaved: () => Promise<void> }) {
  const { notify } = useFeedback()
  const [f, setF] = useState({ name: product.name, slug: product.slug, description: product.description || '', published: product.published, retain: String(product.retain_releases ?? 0) })
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  async function submit(e: FormEvent) {
    e.preventDefault(); if (!f.name.trim()) { setError('请输入产品名称'); return }
    const retain = Number(f.retain.trim() || '0')
    if (!Number.isInteger(retain) || retain < 0 || retain > 1000) { setError('保留版本数须为 0 至 1000 的整数'); return }
    setSaving(true); setError('')
    try { await updateProduct(product.id, { name: f.name.trim(), slug: f.slug.trim(), description: f.description.trim(), published: f.published, retain_releases: retain }); notify('产品已更新', 'success'); await onSaved() }
    catch (err) { setError(err instanceof Error ? err.message : '保存失败') } finally { setSaving(false) }
  }
  return (
    <Modal title="编辑产品" onClose={onClose}>
      <form className="form-stack" onSubmit={submit}>
        <Field label="产品名称"><input className="input" value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} autoFocus /></Field>
        <Field label="路径别名"><input className="input" value={f.slug} onChange={(e) => setF({ ...f, slug: e.target.value })} /></Field>
        <Field label="产品说明"><textarea className="input textarea" value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} rows={3} /></Field>
        <Field label="每个平台保留最近 N 个版本"><input className="input" type="number" min={0} max={1000} value={f.retain} onChange={(e) => setF({ ...f, retain: e.target.value })} /></Field>
        <p className="hint-line">0 表示全部保留；上传新版本后自动删除更早的版本和安装包。</p>
        <label className="check-line"><input type="checkbox" checked={f.published} onChange={(e) => setF({ ...f, published: e.target.checked })} /><span>公开产品（安装页可访问）</span></label>
        {error ? <p className="form-error" role="alert">{error}</p> : null}
        <div className="modal-actions"><button type="button" className="btn btn--soft" onClick={onClose}>取消</button><button type="submit" className="btn btn--primary" disabled={saving}>{saving ? '正在保存…' : '保存'}</button></div>
      </form>
    </Modal>
  )
}

const WEBHOOK_KINDS: [WebhookKind, string][] = [['dingtalk', '钉钉机器人'], ['json', '通用 JSON']]
const WEBHOOK_HINTS: Record<WebhookKind, string> = {
  dingtalk: '在钉钉群设置 → 机器人 → 添加自定义机器人，复制 Webhook 地址。安全设置推荐「加签」，把 SEC 开头的密钥填在下方；如果用「自定义关键词」，关键词请设为「新版本」。',
  json: 'Fenfa 会把版本信息以 JSON POST 到这个地址。填写密钥后，请求头 X-Fenfa-Signature 带有 sha256=HMAC-SHA256(密钥, 请求体)。',
}

function WebhookModal({ productID, onClose }: { productID: string; onClose: () => void }) {
  const { notify, confirm } = useFeedback()
  const [current, setCurrent] = useState<ProductWebhook | null>(null)
  const [f, setF] = useState({ kind: 'dingtalk' as WebhookKind, url: '', secret: '' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    getProductWebhook(productID).then((w) => { setCurrent(w); if (w.kind) setF((c) => ({ ...c, kind: w.kind as WebhookKind })) })
      .catch((e: unknown) => setError(e instanceof Error ? e.message : '加载失败'))
  }, [productID])
  const configured = Boolean(current?.configured)

  async function run(fn: () => Promise<void>) {
    setBusy(true); setError('')
    try { await fn() } catch (e) { setError(e instanceof Error ? e.message : '操作失败') } finally { setBusy(false) }
  }
  function save(e: FormEvent) {
    e.preventDefault()
    if (!configured && !f.url.trim()) { setError('请填写 Webhook 地址'); return }
    void run(async () => {
      setCurrent(await saveProductWebhook(productID, { kind: f.kind, url: f.url.trim() || undefined, secret: f.secret.trim() || undefined }))
      setF((c) => ({ ...c, url: '', secret: '' })); notify('更新通知已保存', 'success')
    })
  }
  async function remove() {
    if (!await confirm({ title: '删除更新通知', message: '删除后，这个产品发布新版本时不再发送通知。', confirmText: '删除', danger: true })) return
    await run(async () => { setCurrent(await deleteProductWebhook(productID)); setF({ kind: 'dingtalk', url: '', secret: '' }); notify('更新通知已删除', 'success') })
  }

  return (
    <Modal title="更新通知" onClose={() => { if (!busy) onClose() }}>
      {current === null && !error ? <p className="empty-line">正在加载…</p> : (
        <form className="form-stack" onSubmit={save}>
          <div className="seg seg--start" role="tablist" aria-label="通知类型">
            {WEBHOOK_KINDS.map(([k, label]) => <button key={k} type="button" role="tab" className={joinClasses('seg-btn', f.kind === k && 'seg-btn--on')} onClick={() => setF({ ...f, kind: k })}>{label}</button>)}
          </div>
          <p className="hint-line">{WEBHOOK_HINTS[f.kind]}</p>
          <Field label="Webhook 地址"><input className="input" value={f.url} onChange={(e) => setF({ ...f, url: e.target.value })} placeholder={configured ? `已配置（${current?.host}），留空保持不变` : 'https://oapi.dingtalk.com/robot/send?access_token=…'} autoComplete="off" /></Field>
          <Field label={f.kind === 'dingtalk' ? '加签密钥（可选）' : '签名密钥（可选）'}><input className="input" type="password" value={f.secret} onChange={(e) => setF({ ...f, secret: e.target.value })} placeholder={current?.secret_set ? '已配置，留空保持不变；要去掉请删除后重新添加' : f.kind === 'dingtalk' ? 'SEC…' : '留空则不签名'} autoComplete="new-password" /></Field>
          <p className="hint-line">同一产品连续上传多个安装包时，会在最后一个上传完成约 2 分钟后合并成一条消息，包含各平台版本、下载链接和更新内容。</p>
          {error ? <p className="form-error" role="alert">{error}</p> : null}
          <div className="modal-actions">
            {configured ? <button type="button" className="btn btn--danger" disabled={busy} onClick={() => void remove()}>删除</button> : null}
            {configured ? <button type="button" className="btn btn--soft" disabled={busy} onClick={() => void run(async () => { await testProductWebhook(productID); notify('测试消息已发送', 'success') })}>发送测试消息</button> : null}
            <button type="submit" className="btn btn--primary" disabled={busy}>{busy ? '正在处理…' : '保存'}</button>
          </div>
        </form>
      )}
    </Modal>
  )
}

const ACCESS_LABELS: Record<AccessMode, string> = { public: '公开', password: '需要密码', link: '仅分享链接' }
const ACCESS_HINTS: Record<AccessMode, string> = {
  public: '拿到安装链接的人都能打开安装页并下载。',
  password: '打开安装页要先输入密码，同一浏览器 30 天内不用再输。分享链接也可以直接打开。',
  link: '只有带分享链接的人能打开安装页，链接到期后失效。',
}
const SHARE_DAYS = [1, 7, 30]

function AccessModal({ product, onClose, onSaved }: { product: ProductDetail['product']; onClose: () => void; onSaved: () => Promise<void> }) {
  const { notify, confirm } = useFeedback()
  const [mode, setMode] = useState<AccessMode>(product.access_mode || 'public')
  const [password, setPassword] = useState('')
  const [links, setLinks] = useState<ShareLink[] | null>(null)
  const [days, setDays] = useState(7)
  const [label, setLabel] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const loadLinks = useCallback(() => listShareLinks(product.id).then(setLinks).catch((e: unknown) => setError(e instanceof Error ? e.message : '加载失败')), [product.id])
  useEffect(() => { void loadLinks() }, [loadLinks])

  async function run(fn: () => Promise<void>) {
    setBusy(true); setError('')
    try { await fn() } catch (e) { setError(e instanceof Error ? e.message : '操作失败') } finally { setBusy(false) }
  }
  function save(e: FormEvent) {
    e.preventDefault()
    if (mode === 'password' && !product.password_set && !password) { setError('请设置访问密码'); return }
    void run(async () => {
      await updateProduct(product.id, { access_mode: mode, ...(password ? { password } : {}) })
      setPassword(''); notify('访问控制已保存', 'success'); await onSaved()
    })
  }
  const create = () => run(async () => {
    const { link } = await createShareLink(product.id, { days, label: label.trim() })
    setLabel(''); await loadLinks()
    notify(await copyText(link.url) ? '分享链接已生成并复制' : '分享链接已生成', 'success')
  })
  async function revoke(l: ShareLink) {
    if (!await confirm({ title: '吊销分享链接', message: '吊销后，这个链接和用它打开过安装页的浏览器都会立即失去访问权限。', confirmText: '吊销', danger: true })) return
    await run(async () => { await deleteShareLink(product.id, l.id); await loadLinks(); notify('分享链接已吊销', 'success') })
  }

  return (
    <Modal title="访问控制" onClose={() => { if (!busy) onClose() }} size="wide">
      <form className="form-stack" onSubmit={save}>
        <div className="seg seg--start" role="tablist" aria-label="访问方式">
          {(Object.keys(ACCESS_LABELS) as AccessMode[]).map((m) => <button key={m} type="button" role="tab" className={joinClasses('seg-btn', mode === m && 'seg-btn--on')} onClick={() => setMode(m)}>{ACCESS_LABELS[m]}</button>)}
        </div>
        <p className="hint-line">{ACCESS_HINTS[mode]}</p>
        {mode === 'password' ? (
          <Field label="访问密码"><input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder={product.password_set ? '已设置，留空保持不变' : '设置访问密码'} autoComplete="new-password" maxLength={128} /></Field>
        ) : null}
        <div className="modal-actions"><button type="submit" className="btn btn--primary" disabled={busy}>{busy ? '正在处理…' : '保存访问方式'}</button></div>
      </form>
      <div className="share-sec">
        <h3 className="sec-title">分享链接</h3>
        <p className="hint-line">在「需要密码」和「仅分享链接」下可用；公开时不需要。复制后发给测试者即可直接打开安装页。</p>
        {links === null ? <p className="empty-line">正在加载…</p> : links.length === 0 ? <p className="empty-line">还没有分享链接。</p> : (
          <div className="share-list">
            {links.map((l) => (
              <div className="share-row" key={l.id}>
                <div className="share-main">
                  <span className="device-name">{l.label || '未备注'}</span>
                  <span className={joinClasses('device-udid', l.expired && 'text-danger')}>{l.expired ? `已过期 · ${formatDateTime(l.expires_at)}` : `有效期至 ${formatDateTime(l.expires_at)}`}</span>
                </div>
                <div className="row-actions">
                  {!l.expired ? <button type="button" className="text-btn" disabled={busy} onClick={async () => { const ok = await copyText(l.url); notify(ok ? '链接已复制' : '复制失败，请手动复制', ok ? 'success' : 'danger') }}>复制链接</button> : null}
                  <button type="button" className="text-btn text-btn--danger" disabled={busy} onClick={() => void revoke(l)}>{l.expired ? '删除' : '吊销'}</button>
                </div>
              </div>
            ))}
          </div>
        )}
        <div className="share-create">
          <select className="input input--compact" value={days} onChange={(e) => setDays(Number(e.target.value))} aria-label="有效期">{SHARE_DAYS.map((d) => <option key={d} value={d}>有效期 {d} 天</option>)}</select>
          <input className="input input--compact share-label" value={label} onChange={(e) => setLabel(e.target.value)} placeholder="备注（可选），例如：外包测试组" maxLength={128} aria-label="备注" />
          <button type="button" className="btn btn--soft" disabled={busy} onClick={() => void create()}>生成分享链接</button>
        </div>
      </div>
      {error ? <p className="form-error" role="alert">{error}</p> : null}
    </Modal>
  )
}

function VariantModal({ productID, platform, variant, onClose, onSaved }: { productID: string; platform: Platform; variant: AdminVariant | null; onClose: () => void; onSaved: (v: AdminVariant) => Promise<void> }) {
  const { notify } = useFeedback()
  const d = PLATFORM_DEFAULTS[platform]
  const [f, setF] = useState({
    platform: variant?.platform || platform, displayName: variant?.display_name || '', identifier: variant?.identifier || '',
    arch: variant?.arch || d.arch, installer: variant?.installer_type || d.installer, minOS: variant?.min_os || d.minOS,
    sortOrder: String(variant?.sort_order ?? 0), published: variant?.published ?? true,
  })
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const changePlatform = (next: Platform) => { const nd = PLATFORM_DEFAULTS[next]; setF((c) => (variant ? { ...c, platform: next } : { ...c, platform: next, arch: nd.arch, installer: nd.installer, minOS: nd.minOS })) }
  async function submit(e: FormEvent) {
    e.preventDefault(); setSaving(true); setError('')
    const payload = { platform: f.platform, display_name: f.displayName.trim(), identifier: f.identifier.trim(), arch: f.arch.trim(), installer_type: f.installer.trim().replace(/^\./, ''), min_os: f.minOS.trim(), sort_order: Number(f.sortOrder) || 0, published: f.published }
    try { const res = variant ? await updateVariant(variant.id, payload) : await createVariant(productID, payload); notify(variant ? '平台已更新' : '平台已添加', 'success'); await onSaved(res.variant) }
    catch (err) { setError(err instanceof Error ? err.message : '保存失败') } finally { setSaving(false) }
  }
  return (
    <Modal title={variant ? '编辑平台' : '添加平台'} onClose={onClose}>
      <form className="form-stack" onSubmit={submit}>
        <Field label="平台"><select className="input" value={f.platform} onChange={(e) => changePlatform(e.target.value as Platform)} disabled={Boolean(variant)}>{PLATFORMS.map((p) => <option key={p} value={p}>{platformLabel(p)}</option>)}</select></Field>
        <div className="field-row">
          <Field label="架构"><input className="input" value={f.arch} onChange={(e) => setF({ ...f, arch: e.target.value })} placeholder="arm64 / x64" /></Field>
          <Field label="安装包类型"><input className="input" value={f.installer} onChange={(e) => setF({ ...f, installer: e.target.value })} placeholder="ipa / dmg" /></Field>
        </div>
        <div className="field-row">
          <Field label="最低系统版本"><input className="input" value={f.minOS} onChange={(e) => setF({ ...f, minOS: e.target.value })} placeholder="17.0" /></Field>
          <Field label="排序"><input className="input" type="number" value={f.sortOrder} onChange={(e) => setF({ ...f, sortOrder: e.target.value })} /></Field>
        </div>
        <Field label="显示名称"><input className="input" value={f.displayName} onChange={(e) => setF({ ...f, displayName: e.target.value })} placeholder="留空则使用产品名称" /></Field>
        <Field label="Bundle ID / 包名"><input className="input" value={f.identifier} onChange={(e) => setF({ ...f, identifier: e.target.value })} placeholder="com.example.app" /></Field>
        <label className="check-line"><input type="checkbox" checked={f.published} onChange={(e) => setF({ ...f, published: e.target.checked })} /><span>上架此平台</span></label>
        {error ? <p className="form-error" role="alert">{error}</p> : null}
        <div className="modal-actions"><button type="button" className="btn btn--soft" onClick={onClose}>取消</button><button type="submit" className="btn btn--primary" disabled={saving}>{saving ? '正在保存…' : variant ? '保存' : '添加'}</button></div>
      </form>
    </Modal>
  )
}

function PublishPanel({ product, variants, initialVariant, onCancel, onPublished }: { product: ProductDetail['product']; variants: AdminVariant[]; initialVariant: AdminVariant; onCancel: () => void; onPublished: () => Promise<void> }) {
  const { notify } = useFeedback()
  const [variantID, setVariantID] = useState(initialVariant.id)
  const [file, setFile] = useState<File | null>(null)
  const [version, setVersion] = useState('')
  const [build, setBuild] = useState('')
  const [changelog, setChangelog] = useState('')
  const [parsing, setParsing] = useState(false)
  const [parseNote, setParseNote] = useState('')
  const [dragging, setDragging] = useState(false)
  const [progress, setProgress] = useState<number | null>(null)
  const [error, setError] = useState('')
  const [receipt, setReceipt] = useState<UploadResponse | null>(null)
  const [pinnedCopied, setPinnedCopied] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const variant = variants.find((v) => v.id === variantID) || initialVariant
  const { platform } = variant
  const accepting = PLATFORM_DEFAULTS[platform].accept
  useEffect(() => { if (!pinnedCopied) return; const t = window.setTimeout(() => setPinnedCopied(false), 2400); return () => window.clearTimeout(t) }, [pinnedCopied])

  async function handleFile(next: File | null) {
    setFile(next); setError(''); setReceipt(null); setParseNote('')
    if (!next || !/\.(ipa|apk)$/i.test(next.name)) return
    setParsing(true)
    try {
      const p = await parseApp(next)
      if (p.version_name || p.version) setVersion(p.version_name || p.version || '')
      const b = p.version_code ?? p.build; if (b !== undefined && b !== '') setBuild(String(b))
      const det = p.bundle_id || p.package_name || p.app_name || ''
      if (det) setParseNote(`已解析 ${det}${p.min_os ? ` · 最低 ${p.min_os}` : ''}`)
    } catch { setParseNote('未能自动解析，请手动填写版本与 Build') } finally { setParsing(false) }
  }
  async function submit(e: FormEvent) {
    e.preventDefault(); if (!file) { setError('请选择安装包文件'); return }; if (!version.trim()) { setError('请填写版本号'); return }
    setError(''); setProgress(0)
    const form = new FormData()
    form.append('variant_id', variant.id); form.append('app_file', file); form.append('version', version.trim())
    if (build.trim()) form.append('build', build.trim()); if (changelog.trim()) form.append('changelog', changelog.trim())
    try { const res = await uploadRelease(form, setProgress); setReceipt(res); setProgress(null); notify('版本已发布', 'success'); await onPublished() }
    catch (err) { setProgress(null); setError(err instanceof Error ? err.message : '上传失败，请重试') }
  }
  const pinnedLink = receipt ? `${window.location.origin}/products/${product.slug}?r=${receipt.release.id}` : ''
  const displaySize = formatBytes(file?.size)
  const previewMeta = [version || '版本', build ? `Build ${build}` : '', displaySize].filter(Boolean).join(' · ')

  return (
    <div className="pub-grid">
      <div className="pub-form-wrap">
        {receipt ? (
          <div className="receipt">
            <strong className="receipt-title">已发布 {releaseLabel(receipt.release.version, receipt.release.build)}</strong>
            <p className="receipt-link">{pinnedLink}</p>
            <div className="row-actions">
              <button type="button" className="btn btn--primary" onClick={async () => { if (await copyText(pinnedLink)) setPinnedCopied(true); else notify('复制失败，请手动复制', 'danger') }}>{pinnedCopied ? '已复制固定链接' : '复制固定链接'}</button>
              <a className="btn btn--soft" href={pinnedLink} target="_blank" rel="noreferrer">查看安装页 ↗</a>
              <button type="button" className="btn btn--ghost" onClick={onCancel}>返回列表</button>
            </div>
          </div>
        ) : progress !== null ? (
          <div className="upload-progress">
            <div className="upload-line"><span>{progress === 100 ? '服务端正在处理安装包' : `正在上传 ${file?.name}`}</span><span className="tabular">{progress}%</span></div>
            <div className="track"><div className="track-fill" style={{ width: `${progress}%` }} /></div>
            <p className="hint-line">请保持页面打开，服务端处理成功后会自动发布。</p>
          </div>
        ) : (
          <form className="form-stack" onSubmit={submit}>
            {variants.length > 1 ? <Field label="目标安装包"><select className="input" value={variantID} onChange={(e) => setVariantID(e.target.value)}>{variants.map((v) => <option key={v.id} value={v.id}>{variantOptLabel(v)}</option>)}</select></Field> : null}
            <label className={joinClasses('drop-zone', dragging && 'drop-zone--over', file && 'drop-zone--filled')} onDragOver={(e) => { e.preventDefault(); setDragging(true) }} onDragLeave={() => setDragging(false)} onDrop={(e: DragEvent<HTMLLabelElement>) => { e.preventDefault(); setDragging(false); const f = e.dataTransfer.files?.[0]; if (f) void handleFile(f) }}>
              <input ref={inputRef} type="file" accept={accepting} onChange={(e) => void handleFile(e.target.files?.[0] || null)} className="visually-hidden" />
              <Icon name="upload" size={20} /><span className="drop-title">{file ? file.name : '选择或拖入安装包'}</span>
              <span className="drop-meta">{file ? displaySize : `${platformLabel(platform)} · 支持 ${accepting}`}</span><span className="drop-action">{file ? '重新选择' : '浏览文件'}</span>
            </label>
            {parsing ? <p className="hint-line">正在解析安装包信息…</p> : null}
            {parseNote ? <p className="hint-line">{parseNote}</p> : null}
            <div className="field-row">
              <Field label="版本"><input className="input" value={version} onChange={(e) => setVersion(e.target.value)} placeholder="2.4.2" /></Field>
              <Field label="Build"><input className="input" value={build} onChange={(e) => setBuild(e.target.value)} placeholder="242" inputMode="numeric" /></Field>
            </div>
            <Field label="更新内容"><textarea className="input textarea" value={changelog} onChange={(e) => setChangelog(e.target.value)} rows={5} placeholder="每行一条更新说明" /></Field>
            {error ? <p className="form-error" role="alert">{error}</p> : null}
            <div className="row-actions"><button type="submit" className="btn btn--primary" disabled={parsing}>发布</button><button type="button" className="btn btn--ghost" onClick={onCancel}>取消</button></div>
          </form>
        )}
      </div>
      <aside className="pub-preview" aria-label="安装页实时预览">
        <span className="preview-icon">{product.icon_url ? <img src={product.icon_url} alt={product.name} /> : <span>{product.name.slice(0, 1).toUpperCase()}</span>}</span>
        <strong className="preview-name">{product.name}</strong><span className="preview-meta">{previewMeta}</span>
        {changelog.trim() ? <p className="preview-note">{firstLine(changelog)}</p> : <p className="preview-note preview-note--empty">填写更新内容后在此预览</p>}
        <span className="preview-cta">{platform === 'ios' ? '安装' : '下载'}</span>
      </aside>
    </div>
  )
}

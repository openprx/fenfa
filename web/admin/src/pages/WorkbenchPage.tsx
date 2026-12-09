import { useCallback, useEffect, useMemo, useRef, useState, type DragEvent, type FormEvent } from 'react'
import { Icon } from '../components/Icon'
import { Modal, useFeedback } from '../components/Feedback'
import {
  copyText,
  createVariant,
  deleteProduct,
  deleteRelease,
  deleteVariant,
  getProduct,
  parseApp,
  updateProduct,
  updateVariant,
  uploadRelease,
  type UploadResponse,
} from '../lib/api'
import {
  firstLine,
  formatBytes,
  formatDateTime,
  isProfileExpired,
  joinClasses,
  platformLabel,
  releaseLabel,
} from '../lib/format'
import { navigate } from '../lib/router'
import type { AdminRelease, AdminVariant, Platform, ProductDetail } from '../types'

interface WorkbenchPageProps {
  productID: string
  onChanged: () => void
}

interface ReleaseRow {
  release: AdminRelease
  variant: AdminVariant
}

const PLATFORMS: Platform[] = ['ios', 'android', 'macos', 'windows', 'linux']

const PLATFORM_DEFAULTS: Record<Platform, { arch: string; installer: string; minOS: string }> = {
  ios: { arch: 'arm64', installer: 'ipa', minOS: '17.0' },
  android: { arch: 'arm64', installer: 'apk', minOS: '12' },
  macos: { arch: 'arm64', installer: 'dmg', minOS: '14.0' },
  windows: { arch: 'x64', installer: 'msi', minOS: '11' },
  linux: { arch: 'x64', installer: 'deb', minOS: '' },
}

function platformAccepts(platform: Platform): string {
  switch (platform) {
    case 'ios':
      return '.ipa'
    case 'android':
      return '.apk'
    case 'macos':
      return '.dmg,.pkg,.zip'
    case 'windows':
      return '.exe,.msi,.zip'
    case 'linux':
      return '.deb,.rpm,.AppImage,.tar.gz,.zip'
  }
}

function variantLabel(variant: AdminVariant): string {
  const parts = [variant.arch, variant.installer_type ? `.${variant.installer_type}` : '', variant.min_os ? `${platformLabel(variant.platform)} ${variant.min_os}+` : '']
  return parts.filter(Boolean).join(' · ')
}

function releaseVersionLabel(release: AdminRelease): string {
  return releaseLabel(release.version, release.build)
}

export function WorkbenchPage({ productID, onChanged }: WorkbenchPageProps) {
  const { notify, confirm } = useFeedback()
  const [detail, setDetail] = useState<ProductDetail | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [activePlatform, setActivePlatform] = useState<Platform>('ios')
  const [activeVariantID, setActiveVariantID] = useState('')
  const [publishing, setPublishing] = useState(false)
  const [editingProduct, setEditingProduct] = useState(false)
  const [editingVariant, setEditingVariant] = useState<AdminVariant | null>(null)
  const [addingVariant, setAddingVariant] = useState(false)
  const [copied, setCopied] = useState(false)
  const [savingState, setSavingState] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const data = await getProduct(productID)
      setDetail(data)
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载失败')
    } finally {
      setLoading(false)
    }
  }, [productID])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 2400)
    return () => window.clearTimeout(timer)
  }, [copied])

  const groups = useMemo(() => {
    const map = new Map<Platform, AdminVariant[]>()
    for (const variant of detail?.variants || []) {
      const list = map.get(variant.platform) || []
      list.push(variant)
      map.set(variant.platform, list)
    }
    return [...map.entries()]
  }, [detail])

  useEffect(() => {
    if (!groups.length) return
    if (!groups.some(([platform]) => platform === activePlatform)) {
      setActivePlatform(groups[0][0])
    }
  }, [groups, activePlatform])

  const activeVariants = useMemo(
    () => groups.find(([platform]) => platform === activePlatform)?.[1] || [],
    [groups, activePlatform],
  )

  useEffect(() => {
    if (!activeVariants.length) {
      setActiveVariantID('')
      return
    }
    if (!activeVariants.some((variant) => variant.id === activeVariantID)) {
      setActiveVariantID(activeVariants[0].id)
    }
  }, [activeVariants, activeVariantID])

  const activeVariant = activeVariants.find((variant) => variant.id === activeVariantID) || activeVariants[0] || null

  const releaseRows = useMemo<ReleaseRow[]>(() => {
    const rows: ReleaseRow[] = []
    for (const variant of activeVariants) {
      for (const release of variant.releases) rows.push({ release, variant })
    }
    return rows.sort((left, right) => new Date(right.release.created_at).getTime() - new Date(left.release.created_at).getTime())
  }, [activeVariants])

  const product = detail?.product

  async function copyInstallLink() {
    if (!product) return
    const ok = await copyText(`${window.location.origin}/products/${product.slug}`)
    if (ok) setCopied(true)
    else notify('复制失败，请手动复制', 'danger')
  }

  async function toggleProductPublished() {
    if (!product) return
    setSavingState(true)
    try {
      await updateProduct(product.id, { published: !product.published })
      await load()
      onChanged()
      notify(product.published ? '产品已下架' : '产品已公开', 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '操作失败', 'danger')
    } finally {
      setSavingState(false)
    }
  }

  async function removeProduct() {
    if (!product) return
    const ok = await confirm({
      title: '删除产品',
      message: `将永久删除「${product.name}」及其全部平台、版本与安装包文件，此操作不可撤销。`,
      confirmText: '删除产品',
      danger: true,
    })
    if (!ok) return
    try {
      await deleteProduct(product.id)
      onChanged()
      notify('产品已删除', 'success')
      navigate('/products')
    } catch (err) {
      notify(err instanceof Error ? err.message : '删除失败', 'danger')
    }
  }

  async function toggleVariantPublished(variant: AdminVariant) {
    try {
      await updateVariant(variant.id, { published: !variant.published })
      await load()
      notify(variant.published ? '平台已下架' : '平台已上架', 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '操作失败', 'danger')
    }
  }

  async function removeVariant(variant: AdminVariant) {
    const ok = await confirm({
      title: '删除平台',
      message: `将删除 ${platformLabel(variant.platform)}${variant.arch ? `（${variant.arch}）` : ''} 及其全部版本与安装包文件。`,
      confirmText: '删除平台',
      danger: true,
    })
    if (!ok) return
    try {
      await deleteVariant(variant.id)
      await load()
      onChanged()
      notify('平台已删除', 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '删除失败', 'danger')
    }
  }

  async function removeRelease(release: AdminRelease) {
    const ok = await confirm({
      title: '删除版本',
      message: `将删除 ${releaseVersionLabel(release)} 及其安装包文件。`,
      confirmText: '删除版本',
      danger: true,
    })
    if (!ok) return
    try {
      await deleteRelease(release.id)
      await load()
      onChanged()
      notify('版本已删除', 'success')
    } catch (err) {
      notify(err instanceof Error ? err.message : '删除失败', 'danger')
    }
  }

  if (loading && !detail) {
    return <p className="empty-line">正在加载产品…</p>
  }

  if (error && !detail) {
    return (
      <div className="empty-block">
        <p>{error}</p>
        <button type="button" className="btn btn--soft" onClick={() => navigate('/products')}>
          返回产品库
        </button>
      </div>
    )
  }

  if (!detail || !product) return null

  return (
    <>
      <a className="back-link" href="#/products">
        <Icon name="back" size={15} />
        返回产品库
      </a>

      <div className="wb-head">
        <div className="wb-identity">
          <span className="prod-icon prod-icon--lg" style={{ color: '#ffffff' }}>
            {product.icon_url ? <img src={product.icon_url} alt={product.name} /> : <span>{product.name.slice(0, 1).toUpperCase()}</span>}
          </span>
          <div>
            <h1 className="page-title">{product.name}</h1>
            <p className="wb-slug">
              /products/{product.slug}
              <span className={joinClasses('state-text', product.published ? 'state-text--on' : 'state-text--off')}>
                {product.published ? '已公开' : '未公开'}
              </span>
            </p>
          </div>
        </div>
        <div className="wb-actions">
          <button type="button" className="btn btn--soft" onClick={copyInstallLink}>
            <Icon name="copy" size={15} />
            {copied ? '已复制链接' : '复制安装链接'}
          </button>
          {publishing ? (
            <button type="button" className="btn btn--ghost" onClick={() => setPublishing(false)}>
              返回列表
            </button>
          ) : (
            <button type="button" className="btn btn--primary" onClick={() => setPublishing(true)} disabled={!activeVariant}>
              发布新版本
            </button>
          )}
        </div>
      </div>

      <div className="wb-manage">
        <button type="button" className="text-btn" onClick={() => setEditingProduct(true)}>
          编辑产品
        </button>
        <span className="dot-sep" aria-hidden="true" />
        <button type="button" className="text-btn" onClick={toggleProductPublished} disabled={savingState}>
          {product.published ? '下架产品' : '公开产品'}
        </button>
        <span className="dot-sep" aria-hidden="true" />
        <button type="button" className="text-btn text-btn--danger" onClick={removeProduct}>
          删除产品
        </button>
      </div>

      {groups.length === 0 ? (
        <div className="empty-block">
          <p>还没有添加平台。</p>
          <button type="button" className="btn btn--primary" onClick={() => setAddingVariant(true)}>
            添加平台
          </button>
        </div>
      ) : (
        <>
          <div className="wb-platform-bar">
            <div className="seg" role="tablist" aria-label="选择平台">
              {groups.map(([platform]) => (
                <button
                  key={platform}
                  type="button"
                  role="tab"
                  className={joinClasses('seg-btn', activePlatform === platform && 'seg-btn--on')}
                  onClick={() => setActivePlatform(platform)}
                >
                  {platformLabel(platform)}
                </button>
              ))}
            </div>
            <div className="wb-platform-tools">
              <button type="button" className="text-btn" onClick={() => setAddingVariant(true)}>
                <Icon name="plus" size={14} />
                添加平台
              </button>
            </div>
          </div>

          {activeVariant ? (
            <div className="wb-variant-line">
              {activeVariants.length > 1 ? (
                <select className="input input--compact" value={activeVariant.id} onChange={(event) => setActiveVariantID(event.target.value)} aria-label="选择安装包架构">
                  {activeVariants.map((variant) => (
                    <option key={variant.id} value={variant.id}>
                      {variant.arch ? `${variant.arch} · ` : ''}
                      {variant.installer_type ? `.${variant.installer_type}` : platformLabel(variant.platform)}
                    </option>
                  ))}
                </select>
              ) : (
                <span className="variant-chip">
                  {variantLabel(activeVariant) || platformLabel(activeVariant.platform)}
                </span>
              )}
              <span className={joinClasses('state-text', activeVariant.published ? 'state-text--on' : 'state-text--off')}>
                {activeVariant.published ? '已上架' : '已下架'}
              </span>
              <span className="wb-variant-actions">
                <button type="button" className="text-btn" onClick={() => setEditingVariant(activeVariant)}>
                  编辑
                </button>
                <span className="dot-sep" aria-hidden="true" />
                <button type="button" className="text-btn" onClick={() => toggleVariantPublished(activeVariant)}>
                  {activeVariant.published ? '下架' : '上架'}
                </button>
                <span className="dot-sep" aria-hidden="true" />
                <button type="button" className="text-btn text-btn--danger" onClick={() => removeVariant(activeVariant)}>
                  删除
                </button>
              </span>
            </div>
          ) : null}

          {publishing && activeVariant ? (
            <PublishPanel
              key={`${activeVariant.id}-${publishing}`}
              product={product}
              variants={activeVariants}
              initialVariant={activeVariant}
              onCancel={() => setPublishing(false)}
              onPublished={async () => {
                await load()
                onChanged()
              }}
            />
          ) : (
            <div className="version-list">
              {releaseRows.length === 0 ? (
                <p className="empty-line">此平台还没有版本。</p>
              ) : (
                releaseRows.map(({ release, variant }) => {
                  const expired = isProfileExpired(release.provisioning_profile)
                  return (
                    <div className="version-row" key={release.id}>
                      <div className="version-main">
                        <span className="version-title">
                          {releaseVersionLabel(release)}
                          {activeVariants.length > 1 && variant.arch ? <span className="version-arch">{variant.arch}</span> : null}
                        </span>
                        <span className="version-note">{firstLine(release.changelog) || release.file_name || '—'}</span>
                      </div>
                      <div className="version-tail">
                        {expired ? <span className="text-danger version-flag">已过期</span> : null}
                        <span>{release.download_count || 0} 次下载</span>
                        <time dateTime={release.created_at}>{formatDateTime(release.created_at)}</time>
                        <button type="button" className="text-btn text-btn--danger" onClick={() => removeRelease(release)}>
                          删除
                        </button>
                      </div>
                    </div>
                  )
                })
              )}
            </div>
          )}
        </>
      )}

      {editingProduct ? (
        <EditProductModal
          product={product}
          onClose={() => setEditingProduct(false)}
          onSaved={async () => {
            setEditingProduct(false)
            await load()
            onChanged()
          }}
        />
      ) : null}

      {editingVariant ? (
        <VariantModal
          productID={product.id}
          platform={editingVariant.platform}
          variant={editingVariant}
          onClose={() => setEditingVariant(null)}
          onSaved={async (variant) => {
            setEditingVariant(null)
            setActivePlatform(variant.platform)
            setActiveVariantID(variant.id)
            await load()
            onChanged()
          }}
        />
      ) : null}

      {addingVariant ? (
        <VariantModal
          productID={product.id}
          platform={activePlatform}
          variant={null}
          onClose={() => setAddingVariant(false)}
          onSaved={async (variant) => {
            setAddingVariant(false)
            setActivePlatform(variant.platform)
            setActiveVariantID(variant.id)
            await load()
            onChanged()
          }}
        />
      ) : null}
    </>
  )
}

function EditProductModal({
  product,
  onClose,
  onSaved,
}: {
  product: ProductDetail['product']
  onClose: () => void
  onSaved: () => Promise<void>
}) {
  const { notify } = useFeedback()
  const [name, setName] = useState(product.name)
  const [slug, setSlug] = useState(product.slug)
  const [description, setDescription] = useState(product.description || '')
  const [published, setPublished] = useState(product.published)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!name.trim()) {
      setError('请输入产品名称')
      return
    }
    setSaving(true)
    setError('')
    try {
      await updateProduct(product.id, {
        name: name.trim(),
        slug: slug.trim(),
        description: description.trim(),
        published,
      })
      notify('产品已更新', 'success')
      await onSaved()
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal title="编辑产品" onClose={onClose}>
      <form className="form-stack" onSubmit={submit}>
        <label className="field">
          <span>产品名称</span>
          <input className="input" value={name} onChange={(event) => setName(event.target.value)} autoFocus />
        </label>
        <label className="field">
          <span>路径别名</span>
          <input className="input" value={slug} onChange={(event) => setSlug(event.target.value)} />
        </label>
        <label className="field">
          <span>产品说明</span>
          <textarea className="input textarea" value={description} onChange={(event) => setDescription(event.target.value)} rows={3} />
        </label>
        <label className="check-line">
          <input type="checkbox" checked={published} onChange={(event) => setPublished(event.target.checked)} />
          <span>公开产品（安装页可访问）</span>
        </label>
        {error ? <p className="form-error" role="alert">{error}</p> : null}
        <div className="modal-actions">
          <button type="button" className="btn btn--soft" onClick={onClose}>
            取消
          </button>
          <button type="submit" className="btn btn--primary" disabled={saving}>
            {saving ? '正在保存…' : '保存'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function VariantModal({
  productID,
  platform,
  variant,
  onClose,
  onSaved,
}: {
  productID: string
  platform: Platform
  variant: AdminVariant | null
  onClose: () => void
  onSaved: (variant: AdminVariant) => Promise<void>
}) {
  const { notify } = useFeedback()
  const defaults = PLATFORM_DEFAULTS[platform]
  const [formPlatform, setFormPlatform] = useState<Platform>(variant?.platform || platform)
  const [displayName, setDisplayName] = useState(variant?.display_name || '')
  const [identifier, setIdentifier] = useState(variant?.identifier || '')
  const [arch, setArch] = useState(variant?.arch || defaults.arch)
  const [installer, setInstaller] = useState(variant?.installer_type || defaults.installer)
  const [minOS, setMinOS] = useState(variant?.min_os || defaults.minOS)
  const [sortOrder, setSortOrder] = useState(String(variant?.sort_order ?? 0))
  const [published, setPublished] = useState(variant?.published ?? true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  function changePlatform(next: Platform) {
    setFormPlatform(next)
    if (!variant) {
      setArch(PLATFORM_DEFAULTS[next].arch)
      setInstaller(PLATFORM_DEFAULTS[next].installer)
      setMinOS(PLATFORM_DEFAULTS[next].minOS)
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    setSaving(true)
    setError('')
    const payload = {
      platform: formPlatform,
      display_name: displayName.trim(),
      identifier: identifier.trim(),
      arch: arch.trim(),
      installer_type: installer.trim().replace(/^\./, ''),
      min_os: minOS.trim(),
      sort_order: Number(sortOrder) || 0,
      published,
    }
    try {
      let saved: AdminVariant
      if (variant) {
        const result = await updateVariant(variant.id, payload)
        saved = result.variant
      } else {
        const result = await createVariant(productID, payload)
        saved = result.variant
      }
      notify(variant ? '平台已更新' : '平台已添加', 'success')
      await onSaved(saved)
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal title={variant ? '编辑平台' : '添加平台'} onClose={onClose}>
      <form className="form-stack" onSubmit={submit}>
        <label className="field">
          <span>平台</span>
          <select className="input" value={formPlatform} onChange={(event) => changePlatform(event.target.value as Platform)} disabled={Boolean(variant)}>
            {PLATFORMS.map((item) => (
              <option key={item} value={item}>
                {platformLabel(item)}
              </option>
            ))}
          </select>
        </label>
        <div className="field-row">
          <label className="field">
            <span>架构</span>
            <input className="input" value={arch} onChange={(event) => setArch(event.target.value)} placeholder="arm64 / x64" />
          </label>
          <label className="field">
            <span>安装包类型</span>
            <input className="input" value={installer} onChange={(event) => setInstaller(event.target.value)} placeholder="ipa / dmg" />
          </label>
        </div>
        <div className="field-row">
          <label className="field">
            <span>最低系统版本</span>
            <input className="input" value={minOS} onChange={(event) => setMinOS(event.target.value)} placeholder="17.0" />
          </label>
          <label className="field">
            <span>排序</span>
            <input className="input" type="number" value={sortOrder} onChange={(event) => setSortOrder(event.target.value)} />
          </label>
        </div>
        <label className="field">
          <span>显示名称</span>
          <input className="input" value={displayName} onChange={(event) => setDisplayName(event.target.value)} placeholder="留空则使用产品名称" />
        </label>
        <label className="field">
          <span>Bundle ID / 包名</span>
          <input className="input" value={identifier} onChange={(event) => setIdentifier(event.target.value)} placeholder="com.example.app" />
        </label>
        <label className="check-line">
          <input type="checkbox" checked={published} onChange={(event) => setPublished(event.target.checked)} />
          <span>上架此平台</span>
        </label>
        {error ? <p className="form-error" role="alert">{error}</p> : null}
        <div className="modal-actions">
          <button type="button" className="btn btn--soft" onClick={onClose}>
            取消
          </button>
          <button type="submit" className="btn btn--primary" disabled={saving}>
            {saving ? '正在保存…' : variant ? '保存' : '添加'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

function PublishPanel({
  product,
  variants,
  initialVariant,
  onCancel,
  onPublished,
}: {
  product: ProductDetail['product']
  variants: AdminVariant[]
  initialVariant: AdminVariant
  onCancel: () => void
  onPublished: () => Promise<void>
}) {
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

  const variant = variants.find((item) => item.id === variantID) || initialVariant
  const platform = variant.platform
  const accepting = platformAccepts(platform)

  useEffect(() => {
    if (!pinnedCopied) return
    const timer = window.setTimeout(() => setPinnedCopied(false), 2400)
    return () => window.clearTimeout(timer)
  }, [pinnedCopied])

  async function handleFile(next: File | null) {
    setFile(next)
    setError('')
    setReceipt(null)
    setParseNote('')
    if (!next) return
    const lower = next.name.toLowerCase()
    if (!lower.endsWith('.ipa') && !lower.endsWith('.apk')) return
    setParsing(true)
    try {
      const parsed = await parseApp(next)
      if (parsed.version_name) setVersion(parsed.version_name)
      else if (parsed.version) setVersion(parsed.version)
      const parsedBuild = parsed.version_code ?? parsed.build
      if (parsedBuild !== undefined && parsedBuild !== '') setBuild(String(parsedBuild))
      const detail = parsed.bundle_id || parsed.package_name || parsed.app_name || ''
      if (detail) setParseNote(`已解析 ${detail}${parsed.min_os ? ` · 最低 ${parsed.min_os}` : ''}`)
    } catch {
      setParseNote('未能自动解析，请手动填写版本与 Build')
    } finally {
      setParsing(false)
    }
  }

  function onDrop(event: DragEvent<HTMLLabelElement>) {
    event.preventDefault()
    setDragging(false)
    const next = event.dataTransfer.files?.[0]
    if (next) void handleFile(next)
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!file) {
      setError('请选择安装包文件')
      return
    }
    if (!version.trim()) {
      setError('请填写版本号')
      return
    }
    setError('')
    setProgress(0)
    const form = new FormData()
    form.append('variant_id', variant.id)
    form.append('app_file', file)
    form.append('version', version.trim())
    if (build.trim()) form.append('build', build.trim())
    if (changelog.trim()) form.append('changelog', changelog.trim())
    try {
      const result = await uploadRelease(form, setProgress)
      setReceipt(result)
      setProgress(null)
      notify('版本已发布', 'success')
      await onPublished()
    } catch (err) {
      setProgress(null)
      setError(err instanceof Error ? err.message : '上传失败，请重试')
    }
  }

  function resetForm() {
    setReceipt(null)
    setFile(null)
    setVersion('')
    setBuild('')
    setChangelog('')
    setParseNote('')
    setError('')
    setPinnedCopied(false)
    onCancel()
  }

  const pinnedLink = receipt ? `${window.location.origin}/products/${product.slug}?r=${receipt.release.id}` : ''
  const displaySize = formatBytes(file?.size)
  const previewMeta = [version || '版本', build ? `Build ${build}` : '', displaySize].filter(Boolean).join(' · ')

  async function copyPinned() {
    if (!pinnedLink) return
    const ok = await copyText(pinnedLink)
    if (ok) setPinnedCopied(true)
    else notify('复制失败，请手动复制', 'danger')
  }

  return (
    <div className="pub-grid">
      <div className="pub-form-wrap">
        {receipt ? (
          <div className="receipt">
            <strong className="receipt-title">
              已发布 {receipt.release.version}
              {receipt.release.build ? ` · Build ${receipt.release.build}` : ''}
            </strong>
            <p className="receipt-link">{pinnedLink}</p>
            <div className="row-actions">
              <button type="button" className="btn btn--primary" onClick={copyPinned}>
                {pinnedCopied ? '已复制固定链接' : '复制固定链接'}
              </button>
              <a className="btn btn--soft" href={pinnedLink} target="_blank" rel="noreferrer">
                查看安装页 ↗
              </a>
              <button type="button" className="btn btn--ghost" onClick={resetForm}>
                返回列表
              </button>
            </div>
          </div>
        ) : progress !== null ? (
          <div className="upload-progress">
            <div className="upload-line">
              <span>{progress === 100 ? '服务端正在处理安装包' : `正在上传 ${file?.name}`}</span>
              <span className="tabular">{progress}%</span>
            </div>
            <div className="track">
              <div className="track-fill" style={{ width: `${progress}%` }} />
            </div>
            <p className="hint-line">请保持页面打开，服务端处理成功后会自动发布。</p>
          </div>
        ) : (
          <form className="form-stack" onSubmit={submit}>
            {variants.length > 1 ? (
              <label className="field">
                <span>目标安装包</span>
                <select className="input" value={variantID} onChange={(event) => setVariantID(event.target.value)}>
                  {variants.map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.arch ? `${item.arch} · ` : ''}
                      {item.installer_type ? `.${item.installer_type}` : platformLabel(item.platform)}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}

            <label
              className={joinClasses('drop-zone', dragging && 'drop-zone--over', file && 'drop-zone--filled')}
              onDragOver={(event) => {
                event.preventDefault()
                setDragging(true)
              }}
              onDragLeave={() => setDragging(false)}
              onDrop={onDrop}
            >
              <input
                ref={inputRef}
                type="file"
                accept={accepting}
                onChange={(event) => void handleFile(event.target.files?.[0] || null)}
                className="visually-hidden"
              />
              <Icon name="upload" size={20} />
              <span className="drop-title">{file ? file.name : '选择或拖入安装包'}</span>
              <span className="drop-meta">
                {file ? displaySize : `${platformLabel(platform)} · 支持 ${accepting}`}
              </span>
              <span className="drop-action">{file ? '重新选择' : '浏览文件'}</span>
            </label>

            {parsing ? <p className="hint-line">正在解析安装包信息…</p> : null}
            {parseNote ? <p className="hint-line">{parseNote}</p> : null}

            <div className="field-row">
              <label className="field">
                <span>版本</span>
                <input className="input" value={version} onChange={(event) => setVersion(event.target.value)} placeholder="2.4.2" />
              </label>
              <label className="field">
                <span>Build</span>
                <input className="input" value={build} onChange={(event) => setBuild(event.target.value)} placeholder="242" inputMode="numeric" />
              </label>
            </div>
            <label className="field">
              <span>更新内容</span>
              <textarea
                className="input textarea"
                value={changelog}
                onChange={(event) => setChangelog(event.target.value)}
                rows={5}
                placeholder="每行一条更新说明"
              />
            </label>

            {error ? <p className="form-error" role="alert">{error}</p> : null}

            <div className="row-actions">
              <button type="submit" className="btn btn--primary" disabled={parsing}>
                发布
              </button>
              <button type="button" className="btn btn--ghost" onClick={onCancel}>
                取消
              </button>
            </div>
          </form>
        )}
      </div>

      <aside className="pub-preview" aria-label="安装页实时预览">
        <span className="preview-icon">
          {product.icon_url ? <img src={product.icon_url} alt={product.name} /> : <span>{product.name.slice(0, 1).toUpperCase()}</span>}
        </span>
        <strong className="preview-name">{product.name}</strong>
        <span className="preview-meta">{previewMeta}</span>
        {changelog.trim() ? (
          <p className="preview-note">{changelog.split(/\r?\n/).filter(Boolean)[0]}</p>
        ) : (
          <p className="preview-note preview-note--empty">填写更新内容后在此预览</p>
        )}
        <span className="preview-cta">{platform === 'ios' ? '安装' : '下载'}</span>
      </aside>
    </div>
  )
}

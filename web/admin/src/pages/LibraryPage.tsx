import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { Icon } from '../components/Icon'
import { Modal, useFeedback } from '../components/Feedback'
import { copyText, createProduct } from '../lib/api'
import { glyphColor, joinClasses, platformLabel, relativeDate, slugify } from '../lib/format'
import { navigate } from '../lib/router'
import type { ProductSummary } from '../types'

interface LibraryPageProps {
  products: ProductSummary[]
  loading: boolean
  reload: () => Promise<void>
}

type Filter = 'all' | 'published' | 'draft'

export function LibraryPage({ products, loading, reload }: LibraryPageProps) {
  const { notify } = useFeedback()
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [creating, setCreating] = useState(false)
  const [newName, setNewName] = useState('')
  const [newSlug, setNewSlug] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [copiedID, setCopiedID] = useState('')

  useEffect(() => {
    if (!copiedID) return
    const timer = window.setTimeout(() => setCopiedID(''), 2400)
    return () => window.clearTimeout(timer)
  }, [copiedID])

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return products.filter((product) => {
      if (filter === 'published' && !product.published) return false
      if (filter === 'draft' && product.published) return false
      if (!needle) return true
      return product.name.toLowerCase().includes(needle) || product.slug.toLowerCase().includes(needle)
    })
  }, [products, query, filter])

  function openCreate() {
    setCreating(true)
    setNewName('')
    setNewSlug('')
    setError('')
  }

  async function submitCreate(event: FormEvent) {
    event.preventDefault()
    const name = newName.trim()
    if (!name) {
      setError('请输入产品名称')
      return
    }
    setSaving(true)
    setError('')
    try {
      const result = await createProduct({ name, slug: newSlug.trim() || slugify(name), published: false })
      setCreating(false)
      await reload()
      notify('产品已创建', 'success')
      navigate(`/products/${result.product.id}`)
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建失败')
    } finally {
      setSaving(false)
    }
  }

  async function copyLink(product: ProductSummary) {
    const ok = await copyText(`${window.location.origin}/products/${product.slug}`)
    if (ok) setCopiedID(product.id)
    else notify('复制失败，请手动复制', 'danger')
  }

  return (
    <>
      <div className="page-head">
        <h1 className="page-title">产品库</h1>
        <button type="button" className="btn btn--primary" onClick={openCreate}>
          <Icon name="plus" />
          新建产品
        </button>
      </div>

      <div className="toolbar toolbar--spread">
        <input
          className="input search"
          type="search"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder="搜索产品名称或路径"
          aria-label="搜索产品"
        />
        <div className="seg" role="tablist" aria-label="筛选状态">
          <button type="button" role="tab" className={joinClasses('seg-btn', filter === 'all' && 'seg-btn--on')} onClick={() => setFilter('all')}>
            全部 ({products.length})
          </button>
          <button type="button" role="tab" className={joinClasses('seg-btn', filter === 'published' && 'seg-btn--on')} onClick={() => setFilter('published')}>
            已公开
          </button>
          <button type="button" role="tab" className={joinClasses('seg-btn', filter === 'draft' && 'seg-btn--on')} onClick={() => setFilter('draft')}>
            未公开
          </button>
        </div>
      </div>

      {loading ? (
        <p className="empty-line">正在加载产品…</p>
      ) : filtered.length === 0 ? (
        <div className="empty-block">
          <p>{products.length === 0 ? '还没有产品。' : '没有匹配的产品。'}</p>
          {products.length === 0 ? (
            <button type="button" className="btn btn--soft" onClick={openCreate}>
              新建第一个产品
            </button>
          ) : null}
        </div>
      ) : (
        <div className="card-grid">
          {filtered.map((product) => {
            const latest = product.latest_version
              ? `${product.latest_version}${product.latest_build ? ` · Build ${product.latest_build}` : ''}`
              : '尚未发布版本'
            return (
              <article className="prod-card" key={product.id}>
                <div className="prod-card-top">
                  <a className="prod-identity" href={`#/products/${product.id}`}>
                    <span className="prod-icon" style={{ color: glyphColor(product.name) }}>
                      {product.icon_url ? (
                        <img src={product.icon_url} alt={product.name} />
                      ) : (
                        <span>{product.name.slice(0, 1).toUpperCase()}</span>
                      )}
                    </span>
                    <span className="prod-names">
                      <span className="prod-name">{product.name}</span>
                      <span className="prod-slug">/products/{product.slug}</span>
                    </span>
                  </a>
                  <span className={joinClasses('state-text', product.published ? 'state-text--on' : 'state-text--off')}>
                    {product.published ? '已公开' : '未公开'}
                  </span>
                </div>

                <div className="prod-meta">
                  <span>{latest}</span>
                  <span className="prod-dim">
                    {product.downloads || 0} 次下载 · {relativeDate(product.latest_release_at || product.updated_at) || '—'}
                  </span>
                </div>

                <p className="prod-platforms">
                  {product.platforms?.length ? product.platforms.map(platformLabel).join(' · ') : '待添加平台'}
                </p>

                <div className="prod-foot">
                  <a className="text-link" href={`#/products/${product.id}`}>
                    管理与发布 →
                  </a>
                  <button type="button" className="copy-btn" onClick={() => copyLink(product)}>
                    <Icon name="copy" size={14} />
                    {copiedID === product.id ? '已复制链接' : '复制链接'}
                  </button>
                </div>
              </article>
            )
          })}
        </div>
      )}

      {creating ? (
        <Modal title="新建产品" onClose={() => setCreating(false)}>
          <form className="form-stack" onSubmit={submitCreate}>
            <label className="field">
              <span>产品名称</span>
              <input
                className="input"
                value={newName}
                onChange={(event) => setNewName(event.target.value)}
                placeholder="例如 iSlate"
                autoFocus
              />
            </label>
            <label className="field">
              <span>路径别名</span>
              <input
                className="input"
                value={newSlug}
                onChange={(event) => setNewSlug(event.target.value)}
                placeholder={slugify(newName) || '例如 islate'}
              />
            </label>
            {error ? <p className="form-error" role="alert">{error}</p> : null}
            <div className="modal-actions">
              <button type="button" className="btn btn--soft" onClick={() => setCreating(false)}>
                取消
              </button>
              <button type="submit" className="btn btn--primary" disabled={saving}>
                {saving ? '正在创建…' : '创建'}
              </button>
            </div>
          </form>
        </Modal>
      ) : null}
    </>
  )
}

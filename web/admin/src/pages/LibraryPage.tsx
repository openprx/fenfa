import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { Icon } from '../components/Icon'
import { Field, Modal, useFeedback } from '../components/Feedback'
import { copyText, createProduct } from '../lib/api'
import { glyphColor, joinClasses, platformLabel, relativeDate, slugify } from '../lib/format'
import { navigate } from '../lib/router'
import type { ProductSummary } from '../types'

type Filter = 'all' | 'published' | 'draft'

export function LibraryPage({ products, loading, reload }: { products: ProductSummary[]; loading: boolean; reload: () => Promise<void> }) {
  const { notify } = useFeedback()
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [creating, setCreating] = useState(false)
  const [newName, setNewName] = useState('')
  const [newSlug, setNewSlug] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [copiedID, setCopiedID] = useState('')
  useEffect(() => { if (!copiedID) return; const t = window.setTimeout(() => setCopiedID(''), 2400); return () => window.clearTimeout(t) }, [copiedID])

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return products.filter((p) => (filter === 'all' || (filter === 'published' ? p.published : !p.published)) && (!q || p.name.toLowerCase().includes(q) || p.slug.toLowerCase().includes(q)))
  }, [products, query, filter])

  const openCreate = () => { setCreating(true); setNewName(''); setNewSlug(''); setError('') }
  async function submitCreate(e: FormEvent) {
    e.preventDefault()
    const name = newName.trim()
    if (!name) { setError('请输入产品名称'); return }
    setSaving(true); setError('')
    try { const res = await createProduct({ name, slug: newSlug.trim() || slugify(name), published: false }); setCreating(false); await reload(); notify('产品已创建', 'success'); navigate(`/products/${res.product.id}`) }
    catch (err) { setError(err instanceof Error ? err.message : '创建失败') } finally { setSaving(false) }
  }

  return (
    <>
      <div className="page-head"><h1 className="page-title">产品库</h1><button type="button" className="btn btn--primary" onClick={openCreate}><Icon name="plus" />新建产品</button></div>
      <div className="toolbar toolbar--spread">
        <input className="input search" type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索产品名称或路径" aria-label="搜索产品" />
        <div className="seg" role="tablist" aria-label="筛选状态">
          {([['all', `全部 (${products.length})`], ['published', '已公开'], ['draft', '未公开']] as [Filter, string][]).map(([k, l]) => (
            <button key={k} type="button" role="tab" className={joinClasses('seg-btn', filter === k && 'seg-btn--on')} onClick={() => setFilter(k)}>{l}</button>
          ))}
        </div>
      </div>
      {loading ? <p className="empty-line">正在加载产品…</p> : filtered.length === 0 ? (
        <div className="empty-block"><p>{products.length === 0 ? '还没有产品。' : '没有匹配的产品。'}</p>{products.length === 0 ? <button type="button" className="btn btn--soft" onClick={openCreate}>新建第一个产品</button> : null}</div>
      ) : (
        <div className="card-grid">
          {filtered.map((p) => (
            <article className="prod-card" key={p.id}>
              <div className="prod-card-top">
                <a className="prod-identity" href={`#/products/${p.id}`}>
                  <span className="prod-icon" style={{ color: glyphColor(p.name) }}>{p.icon_url ? <img src={p.icon_url} alt={p.name} /> : <span>{p.name.slice(0, 1).toUpperCase()}</span>}</span>
                  <span className="prod-names"><span className="prod-name">{p.name}</span><span className="prod-slug">/products/{p.slug}</span></span>
                </a>
                <span className={joinClasses('state-text', p.published ? 'state-text--on' : 'state-text--off')}>{p.published ? '已公开' : '未公开'}</span>
              </div>
              <div className="prod-meta">
                <span>{p.latest_version ? `${p.latest_version}${p.latest_build ? ` · Build ${p.latest_build}` : ''}` : '尚未发布版本'}</span>
                <span className="prod-dim">{p.downloads || 0} 次下载 · {relativeDate(p.latest_release_at || p.updated_at) || '—'}</span>
              </div>
              <p className="prod-platforms">{p.platforms?.length ? p.platforms.map(platformLabel).join(' · ') : '待添加平台'}</p>
              <div className="prod-foot">
                <a className="text-link" href={`#/products/${p.id}`}>管理与发布 →</a>
                <button type="button" className="copy-btn" onClick={async () => { if (await copyText(`${window.location.origin}/products/${p.slug}`)) setCopiedID(p.id); else notify('复制失败，请手动复制', 'danger') }}>
                  <Icon name="copy" size={14} />{copiedID === p.id ? '已复制链接' : '复制链接'}
                </button>
              </div>
            </article>
          ))}
        </div>
      )}
      {creating ? (
        <Modal title="新建产品" onClose={() => setCreating(false)}>
          <form className="form-stack" onSubmit={submitCreate}>
            <Field label="产品名称"><input className="input" value={newName} onChange={(e) => setNewName(e.target.value)} placeholder="例如 iSlate" autoFocus /></Field>
            <Field label="路径别名"><input className="input" value={newSlug} onChange={(e) => setNewSlug(e.target.value)} placeholder={slugify(newName) || '例如 islate'} /></Field>
            {error ? <p className="form-error" role="alert">{error}</p> : null}
            <div className="modal-actions">
              <button type="button" className="btn btn--soft" onClick={() => setCreating(false)}>取消</button>
              <button type="submit" className="btn btn--primary" disabled={saving}>{saving ? '正在创建…' : '创建'}</button>
            </div>
          </form>
        </Modal>
      ) : null}
    </>
  )
}

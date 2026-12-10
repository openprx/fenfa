import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { Field, Modal, useFeedback } from '../components/Feedback'
import { copyText, createToken, deleteToken, getTokenSecret, listTokens, rotateToken, updateToken } from '../lib/api'
import { formatDateTime } from '../lib/format'
import type { AccessToken, ProductSummary } from '../types'

type Editing = { mode: 'create' } | { mode: 'edit'; token: AccessToken }

export function TokensPage({ products }: { products: ProductSummary[] }) {
  const { notify, confirm } = useFeedback()
  const [tokens, setTokens] = useState<AccessToken[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<Editing | null>(null)
  const [shown, setShown] = useState<{ token: AccessToken; kind: 'created' | 'rotated' | 'stored' } | null>(null)

  const load = useCallback(async () => {
    setLoading(true); setError('')
    try { setTokens(await listTokens()) } catch (e) { setError(e instanceof Error ? e.message : '加载失败') } finally { setLoading(false) }
  }, [])
  useEffect(() => { void load() }, [load])

  async function revoke(t: AccessToken) {
    const ok = await confirm({ title: `吊销「${t.name}」的 Token？`, message: '吊销后立即失效，使用它的 CLI 和 MCP 会马上被拒绝。产品和版本不受影响。', confirmText: '吊销', danger: true })
    if (!ok) return
    try { await deleteToken(t.id); setTokens((cur) => cur.filter((x) => x.id !== t.id)); notify('已吊销', 'success') }
    catch (e) { notify(e instanceof Error ? e.message : '吊销失败', 'danger') }
  }

  // Safari may refuse to copy after the request returns; the dialog then lets the admin copy by hand.
  async function copyStored(t: AccessToken) {
    try {
      const secret = await getTokenSecret(t.id)
      if (await copyText(secret)) notify(`已复制${t.name}的 Token`, 'success')
      else setShown({ token: { ...t, token: secret }, kind: 'stored' })
    } catch (e) { notify(e instanceof Error ? e.message : '复制失败', 'danger') }
  }

  async function rotate(t: AccessToken) {
    const ok = await confirm({ title: `轮转「${t.name}」的 Token？`, message: '会生成一个新 Token，旧 Token 立即失效：用它登录的 CLI、MCP、CI 和管理后台会马上被拒绝，需要换成新 Token。使用人和产品权限不变。', confirmText: '轮转', danger: true })
    if (!ok) return
    try { const res = await rotateToken(t.id); setTokens((cur) => cur.map((x) => (x.id === t.id ? res.token : x))); setShown({ token: res.token, kind: 'rotated' }) }
    catch (e) { notify(e instanceof Error ? e.message : '轮转失败', 'danger') }
  }

  return (
    <>
      <div className="page-head">
        <h1 className="page-title">个人 Token</h1>
        <button type="button" className="btn btn--primary" onClick={() => setEditing({ mode: 'create' })}>新建 Token</button>
      </div>
      {error ? <p className="form-error">{error}</p> : null}
      {loading ? <p className="empty-line">正在加载…</p> : tokens.length === 0 ? <p className="empty-line">还没有个人 Token。</p> : (
        <div className="device-list">
          {tokens.map((t) => (
            <div className="token-row" key={t.id}>
              <div className="token-who">
                <span className="device-name">{t.name}</span>
                <span className="device-udid">{t.token_prefix}… · 创建于 {formatDateTime(t.created_at).slice(0, 10)}</span>
              </div>
              <div className="token-chips">
                {t.products.length ? t.products.map((p) => <span className="chip" key={p.id} title={p.name}>{p.slug}</span>)
                  : <span className="chip chip--none">暂无产品（可新建自己的产品）</span>}
              </div>
              <div className="row-actions">
                {t.copyable ? <button type="button" className="text-btn" onClick={() => void copyStored(t)}>复制</button> : null}
                <button type="button" className="text-btn" onClick={() => setEditing({ mode: 'edit', token: t })}>编辑</button>
                <button type="button" className="text-btn" onClick={() => void rotate(t)}>轮转</button>
                <button type="button" className="text-btn text-btn--danger" onClick={() => void revoke(t)}>吊销</button>
              </div>
            </div>
          ))}
        </div>
      )}
      {editing ? (
        <TokenForm editing={editing} products={products} onClose={() => setEditing(null)} onSaved={(t, isNew) => {
          setEditing(null)
          setTokens((cur) => (isNew ? [...cur, t] : cur.map((x) => (x.id === t.id ? t : x))))
          if (isNew) setShown({ token: t, kind: 'created' })
          else notify('已保存', 'success')
        }} />
      ) : null}
      {shown ? <SecretModal token={shown.token} kind={shown.kind} onClose={() => setShown(null)} /> : null}
    </>
  )
}

function TokenForm({ editing, products, onClose, onSaved }: {
  editing: Editing; products: ProductSummary[]; onClose: () => void; onSaved: (t: AccessToken, isNew: boolean) => void
}) {
  const initial = editing.mode === 'edit' ? editing.token : null
  const [name, setName] = useState(initial?.name || '')
  const [picked, setPicked] = useState<Set<string>>(() => new Set(initial?.product_ids || []))
  const [query, setQuery] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase()
    return q ? products.filter((p) => p.name.toLowerCase().includes(q) || p.slug.toLowerCase().includes(q)) : products
  }, [products, query])
  const toggle = (id: string) => setPicked((cur) => { const n = new Set(cur); n.has(id) ? n.delete(id) : n.add(id); return n })

  async function submit(e: FormEvent) {
    e.preventDefault(); if (busy) return
    const next = name.trim()
    if (!next || [...next].length > 128) { setError('使用人须为 1 至 128 个字符'); return }
    setBusy(true); setError('')
    try {
      const input = { name: next, product_ids: [...picked] }
      const res = initial ? await updateToken(initial.id, input) : await createToken(input)
      onSaved(res.token, !initial)
    } catch (err) { setError(err instanceof Error ? err.message : '保存失败') } finally { setBusy(false) }
  }

  return (
    <Modal title={initial ? '编辑 Token' : '新建 Token'} onClose={onClose}>
      <form className="form-stack" onSubmit={submit}>
        <Field label="使用人"><input className="input" value={name} onChange={(e) => setName(e.target.value)} placeholder="例如：张三" autoFocus /></Field>
        <div className="field">
          <span>可操作的产品</span>
          <input className="input input--compact token-search" type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索产品" aria-label="搜索产品" />
          <div className="product-pick">
            {shown.length === 0 ? <p className="empty-line">没有匹配的产品。</p> : shown.map((p) => (
              <label className="check-line" key={p.id}>
                <input type="checkbox" checked={picked.has(p.id)} onChange={() => toggle(p.id)} />
                <span>{p.name}</span><span className="device-udid token-slug">{p.slug}</span>
              </label>
            ))}
          </div>
        </div>
        {error ? <p className="form-error">{error}</p> : null}
        <div className="modal-actions">
          <button type="button" className="btn btn--soft" onClick={onClose}>取消</button>
          <button type="submit" className="btn btn--primary" disabled={busy}>{initial ? '保存' : '创建'}</button>
        </div>
      </form>
    </Modal>
  )
}

function SecretModal({ token, kind, onClose }: { token: AccessToken; kind: 'created' | 'rotated' | 'stored'; onClose: () => void }) {
  const { notify } = useFeedback()
  const secret = token.token || ''
  const title = kind === 'rotated' ? 'Token 已轮转' : kind === 'created' ? 'Token 已创建' : `${token.name}的 Token`
  return (
    <Modal title={title} onClose={onClose}>
      <p className="warn-line">
        {kind === 'stored' ? '复制后交给' + token.name + '。' : '请复制并交给' + token.name + '。'}
        {kind === 'rotated' ? '旧 Token 已失效。' : ''}
        {token.copyable ? '之后也可以在列表里随时再复制。' : '关闭后无法再次查看，丢失可以再次轮转。'}
      </p>
      <div className="secret-box">
        <code>{secret}</code>
        <button type="button" className="copy-btn" onClick={async () => { const ok = await copyText(secret); notify(ok ? '已复制' : '复制失败，请手动选择', ok ? 'success' : 'danger') }}>复制</button>
      </div>
      <p className="hint-line">{token.name}在自己电脑上登录 CLI：</p>
      <pre className="cmd">{`printf '%s' "$TOKEN" | fenfa auth login --server ${window.location.origin} --token-stdin`}</pre>
      <p className="hint-line">接入 MCP：请求头 <code>Authorization: Bearer &lt;Token&gt;</code></p>
      <p className="hint-line">也可以用它登录本管理后台（{window.location.origin}/admin），只会看到分配给自己的产品，并可以新建产品。</p>
      <div className="modal-actions"><button type="button" className="btn btn--primary" onClick={onClose}>我已复制</button></div>
    </Modal>
  )
}

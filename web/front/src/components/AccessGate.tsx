import { useState, type FormEvent } from 'react'
import { AppIcon } from './AppIcon'
import { unlockProduct } from '../lib/api'
import type { AccessMode, ProductInfo } from '../types'

/** Shown instead of the install page until the visitor has access. */
export function AccessGate({ productKey, product, mode, shareInvalid, onUnlocked }: {
  productKey: string; product: ProductInfo; mode: AccessMode; shareInvalid: boolean; onUnlocked: () => void
}) {
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!password || busy) return
    setBusy(true); setError('')
    try { await unlockProduct(productKey, { password }); onUnlocked() }
    catch (err) { setError(err instanceof Error ? err.message : '验证失败，请重试'); setBusy(false) }
  }

  const askPassword = mode === 'password'
  const meta = shareInvalid ? '链接已失效或已过期' : askPassword ? '此安装页需要密码' : '此安装页仅限分享链接访问'
  return (
    <div className="m-page state-page gate-page">
      <header className="m-top"><span className="wordmark">Fenfa</span><span /></header>
      <main className="state-stage">
        <AppIcon product={product} className="app-icon app-icon--state" faded={!askPassword} />
        <h1 className="m-app-name">{product.name}</h1>
        <p className="m-meta">{meta}</p>
        {askPassword ? (
          <form className="gate-form" onSubmit={submit}>
            {shareInvalid ? <p className="gate-note">也可以输入访问密码继续。</p> : null}
            <input className="gate-input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} placeholder="输入访问密码" aria-label="访问密码" autoComplete="current-password" autoFocus />
            {error ? <p className="gate-error" role="alert">{error}</p> : null}
            <button type="submit" className="cta cta--primary cta--wide" disabled={busy || !password}>{busy ? '正在验证…' : '进入'}</button>
          </form>
        ) : <p className="gate-note">{shareInvalid ? '请向发布者索取新的分享链接。' : '请向发布者索取有效的分享链接。'}</p>}
      </main>
    </div>
  )
}

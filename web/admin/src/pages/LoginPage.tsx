import { useRef, useState, type FormEvent } from 'react'
import { Icon } from '../components/Icon'
import { ApiError, setToken, verifyToken } from '../lib/api'

export function LoginPage({ onLogin, notice }: { onLogin: () => void; notice?: string }) {
  const inputRef = useRef<HTMLInputElement>(null)
  const [token, setTokenValue] = useState('')
  const [revealed, setRevealed] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function pasteToken() {
    setError('')
    if (!navigator.clipboard?.readText) { setError('当前浏览器不支持一键粘贴，请手动粘贴'); inputRef.current?.focus(); return }
    try {
      const text = (await navigator.clipboard.readText()).trim()
      if (!text) setError('剪贴板里没有可粘贴的内容')
      else setTokenValue(text)
    } catch { setError('无法读取剪贴板，请手动粘贴') }
    inputRef.current?.focus()
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    const value = token.trim()
    if (!value) { setError('请输入 Token'); return }
    setBusy(true); setError('')
    try { await verifyToken(value); setToken(value); onLogin() }
    catch (err) { setError(err instanceof ApiError && err.status === 403 ? 'Token 无效，请检查后重试' : err instanceof Error ? err.message : '验证失败') }
    finally { setBusy(false) }
  }

  return (
    <div className="login-page">
      <header className="login-top"><span className="wordmark">Fenfa</span></header>
      <main className="login-main">
        <div className="login-panel">
          <h1 className="login-title">管理后台</h1>
          <p className="login-sub">输入管理员 Token，或管理员发给你的个人 Token（ffp_ 开头）。个人 Token 只能看到并管理分配给自己的产品，也可以新建自己的产品。</p>
          {notice ? <p className="login-notice">{notice}</p> : null}
          <form className="login-form" onSubmit={submit}>
            <div className="field">
              <label htmlFor="admin-token">Token</label>
              <div className={token ? 'token-field token-field--filled' : 'token-field'}>
                <input
                  ref={inputRef} id="admin-token" name="admin-token" className="input" type={revealed ? 'text' : 'password'}
                  value={token} placeholder="粘贴或输入 Token" autoFocus autoComplete="off" autoCapitalize="none"
                  autoCorrect="off" spellCheck={false} inputMode="text" enterKeyHint="go"
                  aria-invalid={error ? true : undefined} aria-describedby={error ? 'login-error' : undefined}
                  onChange={(e) => { const v = e.target.value; setTokenValue(v); if (!v) setRevealed(false); if (error) setError('') }}
                />
                <div className="token-actions">
                  {token ? (
                    <button type="button" className="token-action" onClick={() => setRevealed((v) => !v)} aria-label={revealed ? '隐藏 Token' : '显示 Token'} aria-pressed={revealed}>
                      <Icon name={revealed ? 'eye-off' : 'eye'} size={18} />
                    </button>
                  ) : null}
                  <button type="button" className="token-action token-action--paste" onClick={pasteToken}>粘贴</button>
                </div>
              </div>
            </div>
            {error ? <p className="form-error" id="login-error" role="alert">{error}</p> : null}
            <button type="submit" className="btn btn--primary btn--wide" disabled={busy}>{busy ? '正在验证…' : '进入后台'}</button>
          </form>
        </div>
      </main>
    </div>
  )
}
